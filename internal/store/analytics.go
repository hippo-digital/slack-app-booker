package store

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"slacker/internal/model"
)

// ComputeInterviewerStats aggregates outcome metrics per interviewer across the provided interviews.
// If filter has an InterviewerUserID or InterviewerUsername set, only that interviewer's stats are returned.
func ComputeInterviewerStats(items []model.InterviewWithOutcome, filter model.ListFilter) []model.InterviewerStats {
	byUser := make(map[string]*model.InterviewerStats)

	wantID := strings.TrimSpace(filter.InterviewerUserID)
	wantName := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(filter.InterviewerUsername), "@"))

	for _, item := range items {
		if !MatchesFilter(item, filter) {
			continue
		}
		for _, iv := range item.Interviewers {
			if wantID != "" && iv.UserID != wantID {
				continue
			}
			if wantName != "" && strings.ToLower(iv.Username) != wantName {
				continue
			}

			st, ok := byUser[iv.UserID]
			if !ok {
				st = &model.InterviewerStats{
					UserID:   iv.UserID,
					Username: iv.Username,
				}
				byUser[iv.UserID] = st
			} else if st.Username == "" && iv.Username != "" {
				st.Username = iv.Username
			}

			if item.Outcome == nil {
				st.Pending++
				continue
			}

			switch item.Outcome.Outcome {
			case model.OutcomePass:
				st.Passes++
				st.TotalCompleted++
			case model.OutcomeFail:
				st.Fails++
				st.TotalCompleted++
			case model.OutcomeNoShow:
				st.NoShows++
			case model.OutcomeWithdrew:
				st.Withdrew++
			case model.OutcomeCancelled:
				st.Cancelled++
			}
		}
	}

	out := make([]model.InterviewerStats, 0, len(byUser))
	for _, st := range byUser {
		if st.TotalCompleted > 0 {
			pct := (float64(st.Passes) / float64(st.TotalCompleted)) * 100.0
			st.PassRatePct = math.Round(pct*10) / 10
		}
		out = append(out, *st)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalCompleted != out[j].TotalCompleted {
			return out[i].TotalCompleted > out[j].TotalCompleted
		}
		if out[i].PassRatePct != out[j].PassRatePct {
			return out[i].PassRatePct > out[j].PassRatePct
		}
		return out[i].Username < out[j].Username
	})

	return out
}

// InterviewsToCSV serializes a slice of interviews (with optional outcomes) to CSV bytes.
// Set includeAudit to true to append hidden audit columns (created_at, created_by, source_channel).
func InterviewsToCSV(items []model.InterviewWithOutcome, includeAudit bool) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	header := []string{
		"id",
		"candidate_initials",
		"scheduled_at_utc",
		"scheduled_at_uk",
		"interviewers",
		"status",
		"outcome",
		"outcome_notes",
	}
	if includeAudit {
		header = append(header,
			"created_at_utc",
			"created_by_user_id",
			"created_by_username",
			"source_channel_id",
			"source_channel_name",
		)
	}
	if err := w.Write(header); err != nil {
		return nil, fmt.Errorf("write csv header: %w", err)
	}

	for _, item := range items {
		names := make([]string, 0, len(item.Interviewers))
		for _, iv := range item.Interviewers {
			if iv.Username != "" {
				names = append(names, "@"+iv.Username)
			} else {
				names = append(names, iv.UserID)
			}
		}

		outcomeStr := "pending"
		notesStr := ""
		if item.Outcome != nil {
			outcomeStr = string(item.Outcome.Outcome)
			notesStr = item.Outcome.Notes
		}

		row := []string{
			item.ID,
			item.CandidateInitials,
			item.ScheduledAt.UTC().Format(time.RFC3339),
			model.FormatUK(item.ScheduledAt),
			strings.Join(names, "; "),
			string(item.Status),
			outcomeStr,
			notesStr,
		}
		if includeAudit {
			row = append(row,
				item.CreatedAt.UTC().Format(time.RFC3339),
				item.CreatedByUserID,
				item.CreatedByUsername,
				item.SourceChannelID,
				item.SourceChannelName,
			)
		}
		if err := w.Write(row); err != nil {
			return nil, fmt.Errorf("write csv row for %s: %w", item.ID, err)
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("flush csv: %w", err)
	}
	return buf.Bytes(), nil
}

// StatsToCSV serializes interviewer trend statistics to CSV bytes.
func StatsToCSV(stats []model.InterviewerStats) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	header := []string{
		"user_id",
		"username",
		"total_completed",
		"passes",
		"fails",
		"pass_rate_pct",
		"no_shows",
		"withdrew",
		"cancelled",
		"pending",
	}
	if err := w.Write(header); err != nil {
		return nil, fmt.Errorf("write stats csv header: %w", err)
	}

	for _, s := range stats {
		row := []string{
			s.UserID,
			s.Username,
			strconv.Itoa(s.TotalCompleted),
			strconv.Itoa(s.Passes),
			strconv.Itoa(s.Fails),
			fmt.Sprintf("%.1f", s.PassRatePct),
			strconv.Itoa(s.NoShows),
			strconv.Itoa(s.Withdrew),
			strconv.Itoa(s.Cancelled),
			strconv.Itoa(s.Pending),
		}
		if err := w.Write(row); err != nil {
			return nil, fmt.Errorf("write stats csv row for %s: %w", s.UserID, err)
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("flush stats csv: %w", err)
	}
	return buf.Bytes(), nil
}
