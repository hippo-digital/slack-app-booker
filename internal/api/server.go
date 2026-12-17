package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"slacker/internal/model"
	"slacker/internal/slack"
	"slacker/internal/store"
)

// Config configures the HTTP API and Slack webhook server.
type Config struct {
	SlackSigningSecret string
	SlackTeamID        string
	// APIToken protects /api/v1/* routes via Bearer auth. If empty, /api/v1/* routes are disabled.
	APIToken string
	Now      func() time.Time
}

// Server serves Slack slash command webhooks and optional authenticated REST endpoints.
type Server struct {
	store    store.Store
	uploader slack.FileUploader
	cfg      Config
	mux      *http.ServeMux
}

// NewServer constructs a Server and registers all routes.
func NewServer(st store.Store, uploader slack.FileUploader, cfg Config) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	s := &Server{
		store:    st,
		uploader: uploader,
		cfg:      cfg,
		mux:      http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("POST /slack/commands", s.handleSlackCommand)

	// Authenticated REST API endpoints
	s.mux.Handle("POST /api/v1/interviews", s.requireBearerAuth(http.HandlerFunc(s.handleAPICreateInterview)))
	s.mux.Handle("GET /api/v1/interviews", s.requireBearerAuth(http.HandlerFunc(s.handleAPIListInterviews)))
	s.mux.Handle("GET /api/v1/interviews/{id}", s.requireBearerAuth(http.HandlerFunc(s.handleAPIGetInterview)))
	s.mux.Handle("DELETE /api/v1/interviews/{id}", s.requireBearerAuth(http.HandlerFunc(s.handleAPICancelInterview)))
	s.mux.Handle("PUT /api/v1/interviews/{id}/outcome", s.requireBearerAuth(http.HandlerFunc(s.handleAPIPutOutcome)))
	s.mux.Handle("GET /api/v1/analytics/interviewers", s.requireBearerAuth(http.HandlerFunc(s.handleAPIInterviewerStats)))
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) requireBearerAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.APIToken == "" {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "rest api is disabled"})
			return
		}
		auth := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if !strings.HasPrefix(auth, prefix) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing bearer token"})
			return
		}
		token := strings.TrimPrefix(auth, prefix)
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.APIToken)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid bearer token"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleSlackCommand(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}

	if err := slack.VerifyRequest(s.cfg.SlackSigningSecret, r.Header, body, s.cfg.Now()); err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	cmd, err := slack.ParseSlashCommand(body)
	if err != nil {
		writeJSON(w, http.StatusOK, slack.Ephemeral("Could not parse Slack payload: "+err.Error()))
		return
	}

	if s.cfg.SlackTeamID != "" && cmd.TeamID != s.cfg.SlackTeamID {
		http.Error(w, "forbidden workspace", http.StatusForbidden)
		return
	}

	parsed, err := slack.ParseCommandText(cmd.Text)
	if err != nil {
		writeJSON(w, http.StatusOK, slack.Ephemeral("Error: "+err.Error()))
		return
	}

	var resp slack.Response
	switch parsed.Action {
	case slack.ActionHelp:
		resp = slack.Ephemeral(slack.HelpText())
	case slack.ActionBook:
		resp = s.execSlackBook(r, cmd, parsed)
	case slack.ActionRemove:
		resp = s.execSlackRemove(r, cmd, parsed)
	case slack.ActionOutcome:
		resp = s.execSlackOutcome(r, cmd, parsed)
	case slack.ActionList:
		resp = s.execSlackList(r, cmd, parsed)
	case slack.ActionStats:
		resp = s.execSlackStats(r, cmd, parsed)
	default:
		resp = slack.Ephemeral(slack.HelpText())
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) execSlackBook(r *http.Request, cmd slack.SlashCommand, parsed slack.ParsedCommand) slack.Response {
	id, err := model.NewBookingID()
	if err != nil {
		return slack.Ephemeral("Failed to generate booking ID.")
	}

	iv := model.Interview{
		ID:                id,
		CandidateInitials: parsed.CandidateInitials,
		ScheduledAt:       parsed.ScheduledAt,
		Interviewers:      parsed.Interviewers,
		Status:            model.StatusScheduled,
		CreatedAt:         s.cfg.Now().UTC(),
		CreatedByUserID:   cmd.UserID,
		CreatedByUsername: cmd.UserName,
		SourceChannelID:   cmd.ChannelID,
		SourceChannelName: cmd.ChannelName,
	}

	created, err := s.store.CreateInterview(r.Context(), iv)
	if err != nil {
		return slack.Ephemeral("Could not book interview: " + err.Error())
	}

	mentions := formatInterviewerMentions(created.Interviewers)
	msg := fmt.Sprintf(
		"Booked interview `%s` for candidate *%s* on *%s* (`%s`) with %s (booked by <@%s>).",
		created.ID,
		created.CandidateInitials,
		model.FormatUK(created.ScheduledAt),
		created.ScheduledAt.UTC().Format(time.RFC3339),
		mentions,
		cmd.UserID,
	)
	return slack.InChannel(msg)
}

func (s *Server) execSlackRemove(r *http.Request, cmd slack.SlashCommand, parsed slack.ParsedCommand) slack.Response {
	cancelled, err := s.store.CancelInterview(r.Context(), parsed.BookingID, cmd.UserID, s.cfg.Now().UTC())
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			return slack.Ephemeral(fmt.Sprintf("Booking `%s` was not found.", parsed.BookingID))
		case errors.Is(err, store.ErrAlreadyCancelled):
			return slack.Ephemeral(fmt.Sprintf("Booking `%s` is already cancelled.", parsed.BookingID))
		default:
			return slack.Ephemeral("Could not remove booking: " + err.Error())
		}
	}

	msg := fmt.Sprintf(
		"Removed interview `%s` (candidate *%s*, scheduled *%s*) — cancelled by <@%s>.",
		cancelled.ID,
		cancelled.CandidateInitials,
		model.FormatUK(cancelled.ScheduledAt),
		cmd.UserID,
	)
	return slack.InChannel(msg)
}

func (s *Server) execSlackOutcome(r *http.Request, cmd slack.SlashCommand, parsed slack.ParsedCommand) slack.Response {
	out := model.Outcome{
		InterviewID:        parsed.BookingID,
		Outcome:            parsed.OutcomeValue,
		Notes:              parsed.OutcomeNotes,
		RecordedAt:         s.cfg.Now().UTC(),
		RecordedByUserID:   cmd.UserID,
		RecordedByUsername: cmd.UserName,
		SourceChannelID:    cmd.ChannelID,
	}

	saved, err := s.store.PutOutcome(r.Context(), out)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return slack.Ephemeral(fmt.Sprintf("Booking `%s` was not found.", parsed.BookingID))
		}
		return slack.Ephemeral("Could not record outcome: " + err.Error())
	}

	msg := fmt.Sprintf(
		"Recorded outcome *%s* for interview `%s` (by <@%s>).",
		saved.Outcome,
		saved.InterviewID,
		cmd.UserID,
	)
	if saved.Notes != "" {
		msg += fmt.Sprintf("\n> %s", saved.Notes)
	}
	return slack.InChannel(msg)
}

func (s *Server) execSlackList(r *http.Request, cmd slack.SlashCommand, parsed slack.ParsedCommand) slack.Response {
	filter := parsed.Filter
	if !parsed.AllChannels {
		filter.SourceChannelID = cmd.ChannelID
	}

	items, err := s.store.ListInterviews(r.Context(), filter)
	if err != nil {
		return slack.Ephemeral("Could not list interviews: " + err.Error())
	}

	if parsed.CSV {
		if s.uploader == nil {
			return slack.Ephemeral("CSV upload is not configured (missing Slack bot token).")
		}
		csvData, err := store.InterviewsToCSV(items, false)
		if err != nil {
			return slack.Ephemeral("Could not generate CSV: " + err.Error())
		}
		filename := fmt.Sprintf("interviews-%s.csv", s.cfg.Now().UTC().Format("20060102-150405"))
		if err := s.uploader.UploadPrivateCSV(r.Context(), cmd.UserID, filename, "Interviews Export", csvData); err != nil {
			return slack.Ephemeral("Could not upload CSV to your DMs: " + err.Error())
		}
		return slack.Ephemeral(fmt.Sprintf("Sent `%s` (%d interviews) to your DMs.", filename, len(items)))
	}

	if len(items) == 0 {
		return slack.Ephemeral("No interviews matched your filter.")
	}

	var b strings.Builder
	fmt.Fprintf(&b, "*Interviews (%d):*\n```", len(items))
	fmt.Fprintf(&b, "%-12s  %-4s  %-20s  %-10s  %s\n", "ID", "CAND", "WHEN (UK)", "OUTCOME", "INTERVIEWERS")
	for _, it := range items {
		outStr := "pending"
		if it.Outcome != nil {
			outStr = string(it.Outcome.Outcome)
		}
		if it.Status == model.StatusCancelled {
			outStr = "cancelled"
		}
		names := make([]string, 0, len(it.Interviewers))
		for _, iv := range it.Interviewers {
			names = append(names, "@"+iv.Username)
		}
		fmt.Fprintf(&b, "%-12s  %-4s  %-20s  %-10s  %s\n",
			it.ID,
			it.CandidateInitials,
			model.FormatUK(it.ScheduledAt),
			outStr,
			strings.Join(names, ", "),
		)
	}
	b.WriteString("```")
	return slack.Ephemeral(b.String())
}

func (s *Server) execSlackStats(r *http.Request, cmd slack.SlashCommand, parsed slack.ParsedCommand) slack.Response {
	filter := parsed.Filter
	if !parsed.AllChannels {
		filter.SourceChannelID = cmd.ChannelID
	}

	items, err := s.store.ListInterviews(r.Context(), filter)
	if err != nil {
		return slack.Ephemeral("Could not load interviews for stats: " + err.Error())
	}

	stats := store.ComputeInterviewerStats(items, filter)
	if parsed.CSV {
		if s.uploader == nil {
			return slack.Ephemeral("CSV upload is not configured (missing Slack bot token).")
		}
		csvData, err := store.StatsToCSV(stats)
		if err != nil {
			return slack.Ephemeral("Could not generate stats CSV: " + err.Error())
		}
		filename := fmt.Sprintf("interviewer-stats-%s.csv", s.cfg.Now().UTC().Format("20060102-150405"))
		if err := s.uploader.UploadPrivateCSV(r.Context(), cmd.UserID, filename, "Interviewer Stats Export", csvData); err != nil {
			return slack.Ephemeral("Could not upload stats CSV to your DMs: " + err.Error())
		}
		return slack.Ephemeral(fmt.Sprintf("Sent `%s` (%d interviewers) to your DMs.", filename, len(stats)))
	}

	if len(stats) == 0 {
		return slack.Ephemeral("No interviewer stats available for that filter.")
	}

	var b strings.Builder
	b.WriteString("*Interviewer Outcome Trends:*\n```")
	fmt.Fprintf(&b, "%-16s  %5s  %4s  %4s  %6s  %7s\n", "INTERVIEWER", "TOTAL", "PASS", "FAIL", "PASS%", "PENDING")
	for _, st := range stats {
		fmt.Fprintf(&b, "%-16s  %5d  %4d  %4d  %5.1f%%  %7d\n",
			"@"+st.Username,
			st.TotalCompleted,
			st.Passes,
			st.Fails,
			st.PassRatePct,
			st.Pending,
		)
	}
	b.WriteString("```")
	return slack.Ephemeral(b.String())
}

// --- REST API Handlers ---

func (s *Server) handleAPICreateInterview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CandidateInitials string              `json:"candidate_initials"`
		ScheduledAt       string              `json:"scheduled_at"`
		Interviewers      []model.Interviewer `json:"interviewers"`
		CreatedByUserID   string              `json:"created_by_user_id"`
		CreatedByUsername string              `json:"created_by_username"`
		SourceChannelID   string              `json:"source_channel_id"`
		SourceChannelName string              `json:"source_channel_name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}

	sched, err := model.ParseDateTimeUK(req.ScheduledAt)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	id, err := model.NewBookingID()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate id"})
		return
	}

	iv := model.Interview{
		ID:                id,
		CandidateInitials: req.CandidateInitials,
		ScheduledAt:       sched,
		Interviewers:      req.Interviewers,
		Status:            model.StatusScheduled,
		CreatedAt:         s.cfg.Now().UTC(),
		CreatedByUserID:   req.CreatedByUserID,
		CreatedByUsername: req.CreatedByUsername,
		SourceChannelID:   req.SourceChannelID,
		SourceChannelName: req.SourceChannelName,
	}

	created, err := s.store.CreateInterview(r.Context(), iv)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAPIGetInterview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	item, err := s.store.GetInterview(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleAPIListInterviews(w http.ResponseWriter, r *http.Request) {
	filter, err := parseQueryFilter(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	items, err := s.store.ListInterviews(r.Context(), filter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if strings.EqualFold(r.URL.Query().Get("format"), "csv") {
		includeAudit := strings.EqualFold(r.URL.Query().Get("audit"), "true")
		csvBytes, err := store.InterviewsToCSV(items, includeAudit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="interviews.csv"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(csvBytes)
		return
	}

	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleAPICancelInterview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	deletedBy := r.URL.Query().Get("deleted_by")
	if deletedBy == "" {
		deletedBy = "api"
	}

	cancelled, err := s.store.CancelInterview(r.Context(), id, deletedBy, s.cfg.Now().UTC())
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		case errors.Is(err, store.ErrAlreadyCancelled):
			writeJSON(w, http.StatusConflict, map[string]string{"error": "already cancelled"})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, cancelled)
}

func (s *Server) handleAPIPutOutcome(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Outcome            string `json:"outcome"`
		Notes              string `json:"notes"`
		RecordedByUserID   string `json:"recorded_by_user_id"`
		RecordedByUsername string `json:"recorded_by_username"`
		SourceChannelID    string `json:"source_channel_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	ov, err := model.ParseOutcome(req.Outcome)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	out := model.Outcome{
		InterviewID:        id,
		Outcome:            ov,
		Notes:              req.Notes,
		RecordedAt:         s.cfg.Now().UTC(),
		RecordedByUserID:   req.RecordedByUserID,
		RecordedByUsername: req.RecordedByUsername,
		SourceChannelID:    req.SourceChannelID,
	}
	saved, err := s.store.PutOutcome(r.Context(), out)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "interview not found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleAPIInterviewerStats(w http.ResponseWriter, r *http.Request) {
	filter, err := parseQueryFilter(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	items, err := s.store.ListInterviews(r.Context(), filter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	stats := store.ComputeInterviewerStats(items, filter)
	if strings.EqualFold(r.URL.Query().Get("format"), "csv") {
		csvBytes, err := store.StatsToCSV(stats)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="interviewer-stats.csv"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(csvBytes)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func parseQueryFilter(r *http.Request) (model.ListFilter, error) {
	q := r.URL.Query()
	f := model.ListFilter{
		InterviewerUserID:   q.Get("user_id"),
		InterviewerUsername: q.Get("user"),
		CandidateInitials:   q.Get("candidate"),
		SourceChannelID:     q.Get("channel"),
		Outcome:             q.Get("outcome"),
		IncludeCancelled:    strings.EqualFold(q.Get("include_cancelled"), "true"),
	}
	if fromStr := q.Get("from"); fromStr != "" {
		t, err := model.ParseDateBoundUK(fromStr, false)
		if err != nil {
			return model.ListFilter{}, err
		}
		f.From = &t
	}
	if toStr := q.Get("to"); toStr != "" {
		t, err := model.ParseDateBoundUK(toStr, true)
		if err != nil {
			return model.ListFilter{}, err
		}
		f.To = &t
	}
	return f, nil
}

func formatInterviewerMentions(interviewers []model.Interviewer) string {
	parts := make([]string, 0, len(interviewers))
	for _, iv := range interviewers {
		if strings.HasPrefix(iv.UserID, "U") || strings.HasPrefix(iv.UserID, "W") {
			parts = append(parts, fmt.Sprintf("<@%s>", iv.UserID))
		} else {
			parts = append(parts, "@"+iv.Username)
		}
	}
	return strings.Join(parts, ", ")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
