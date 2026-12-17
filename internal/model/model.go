package model

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// InterviewStatus represents the lifecycle status of a booked interview.
type InterviewStatus string

const (
	StatusScheduled InterviewStatus = "scheduled"
	StatusCancelled InterviewStatus = "cancelled"
)

// OutcomeValue represents the recorded outcome of an interview.
type OutcomeValue string

const (
	OutcomePass      OutcomeValue = "pass"
	OutcomeFail      OutcomeValue = "fail"
	OutcomeNoShow    OutcomeValue = "no_show"
	OutcomeWithdrew  OutcomeValue = "withdrew"
	OutcomeCancelled OutcomeValue = "cancelled"
)

// ValidOutcomes lists all accepted outcome values.
var ValidOutcomes = []OutcomeValue{
	OutcomePass,
	OutcomeFail,
	OutcomeNoShow,
	OutcomeWithdrew,
	OutcomeCancelled,
}

// IsValid reports whether the outcome value is one of the allowed enum values.
func (o OutcomeValue) IsValid() bool {
	switch o {
	case OutcomePass, OutcomeFail, OutcomeNoShow, OutcomeWithdrew, OutcomeCancelled:
		return true
	default:
		return false
	}
}

// ParseOutcome normalizes and validates an outcome string.
func ParseOutcome(s string) (OutcomeValue, error) {
	v := OutcomeValue(strings.ToLower(strings.TrimSpace(s)))
	if !v.IsValid() {
		return "", fmt.Errorf("invalid outcome %q: must be one of pass, fail, no_show, withdrew, cancelled", s)
	}
	return v, nil
}

// Interviewer identifies a Slack user participating in an interview.
type Interviewer struct {
	UserID   string `json:"user_id" dynamodbav:"user_id"`
	Username string `json:"username" dynamodbav:"username"`
}

// Interview represents a booked interview record in booker_interviews.
type Interview struct {
	ID                string          `json:"id" dynamodbav:"id"`
	CandidateInitials string          `json:"candidate_initials" dynamodbav:"candidate_initials"`
	ScheduledAt       time.Time       `json:"scheduled_at" dynamodbav:"-"`
	Interviewers      []Interviewer   `json:"interviewers" dynamodbav:"interviewers"`
	Status            InterviewStatus `json:"status" dynamodbav:"status"`

	// Hidden audit metadata populated automatically from Slack context.
	CreatedAt         time.Time `json:"created_at" dynamodbav:"-"`
	CreatedByUserID   string    `json:"created_by_user_id" dynamodbav:"created_by_user_id"`
	CreatedByUsername string    `json:"created_by_username" dynamodbav:"created_by_username"`
	SourceChannelID   string    `json:"source_channel_id" dynamodbav:"source_channel_id"`
	SourceChannelName string    `json:"source_channel_name" dynamodbav:"source_channel_name"`

	// Soft-delete metadata.
	DeletedAt       *time.Time `json:"deleted_at,omitempty" dynamodbav:"-"`
	DeletedByUserID string     `json:"deleted_by_user_id,omitempty" dynamodbav:"deleted_by_user_id,omitempty"`
}

// Validate checks that an Interview has all required fields in valid form.
func (i *Interview) Validate() error {
	if strings.TrimSpace(i.ID) == "" {
		return errors.New("interview id is required")
	}
	initials, err := NormalizeInitials(i.CandidateInitials)
	if err != nil {
		return err
	}
	i.CandidateInitials = initials

	if i.ScheduledAt.IsZero() {
		return errors.New("scheduled_at is required")
	}
	if len(i.Interviewers) == 0 {
		return errors.New("at least one interviewer is required")
	}
	seen := make(map[string]struct{}, len(i.Interviewers))
	for idx, iv := range i.Interviewers {
		uid := strings.TrimSpace(iv.UserID)
		if uid == "" {
			return fmt.Errorf("interviewer[%d] user_id is required", idx)
		}
		if _, dup := seen[uid]; dup {
			return fmt.Errorf("duplicate interviewer user_id %q", uid)
		}
		seen[uid] = struct{}{}
	}
	if i.Status == "" {
		i.Status = StatusScheduled
	}
	if i.Status != StatusScheduled && i.Status != StatusCancelled {
		return fmt.Errorf("invalid status %q", i.Status)
	}
	if strings.TrimSpace(i.CreatedByUserID) == "" {
		return errors.New("created_by_user_id is required")
	}
	if strings.TrimSpace(i.SourceChannelID) == "" {
		return errors.New("source_channel_id is required")
	}
	return nil
}

// Outcome represents an interview result stored in booker_outcomes.
type Outcome struct {
	InterviewID        string       `json:"interview_id" dynamodbav:"interview_id"`
	Outcome            OutcomeValue `json:"outcome" dynamodbav:"outcome"`
	Notes              string       `json:"notes,omitempty" dynamodbav:"notes,omitempty"`
	RecordedAt         time.Time    `json:"recorded_at" dynamodbav:"-"`
	RecordedByUserID   string       `json:"recorded_by_user_id" dynamodbav:"recorded_by_user_id"`
	RecordedByUsername string       `json:"recorded_by_username" dynamodbav:"recorded_by_username"`
	SourceChannelID    string       `json:"source_channel_id" dynamodbav:"source_channel_id"`
}

// Validate checks that an Outcome has all required fields in valid form.
func (o *Outcome) Validate() error {
	if strings.TrimSpace(o.InterviewID) == "" {
		return errors.New("interview_id is required")
	}
	if !o.Outcome.IsValid() {
		return fmt.Errorf("invalid outcome %q", o.Outcome)
	}
	if strings.TrimSpace(o.RecordedByUserID) == "" {
		return errors.New("recorded_by_user_id is required")
	}
	if strings.TrimSpace(o.SourceChannelID) == "" {
		return errors.New("source_channel_id is required")
	}
	return nil
}

// InterviewWithOutcome joins an interview booking with its optional outcome.
type InterviewWithOutcome struct {
	Interview
	Outcome *Outcome `json:"outcome,omitempty"`
}

// ListFilter defines optional filters when listing interviews or computing stats.
type ListFilter struct {
	InterviewerUserID   string
	InterviewerUsername string
	CandidateInitials   string
	SourceChannelID     string
	From                *time.Time
	To                  *time.Time
	// Outcome filters by outcome value, or "pending" for interviews with no outcome recorded yet.
	Outcome          string
	IncludeCancelled bool
}

// InterviewerStats holds aggregated outcome counts and pass rate for an interviewer.
type InterviewerStats struct {
	UserID         string  `json:"user_id"`
	Username       string  `json:"username"`
	TotalCompleted int     `json:"total_completed"` // Passes + Fails
	Passes         int     `json:"passes"`
	Fails          int     `json:"fails"`
	NoShows        int     `json:"no_shows"`
	Withdrew       int     `json:"withdrew"`
	Cancelled      int     `json:"cancelled"`
	Pending        int     `json:"pending"`
	PassRatePct    float64 `json:"pass_rate_pct"`
}

// NewBookingID generates a short, human-friendly booking ID like "bk_7f3a9c12".
func NewBookingID() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate booking id: %w", err)
	}
	return "bk_" + hex.EncodeToString(b[:]), nil
}

// NormalizeInitials trims, uppercases, and validates candidate initials (1-6 ASCII letters).
func NormalizeInitials(raw string) (string, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if len(s) < 1 || len(s) > 6 {
		return "", fmt.Errorf("candidate initials %q must be 1-6 letters", raw)
	}
	for _, r := range s {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) {
			return "", fmt.Errorf("candidate initials %q must contain only letters", raw)
		}
	}
	return s, nil
}

var ukLocation *time.Location

func init() {
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		// Fallback to UTC if tzdata is missing in minimal environments.
		loc = time.UTC
	}
	ukLocation = loc
}

// UKLocation returns the Europe/London time.Location.
func UKLocation() *time.Location {
	return ukLocation
}

// ParseDateTimeUK parses an ISO-8601/RFC3339 datetime or common naive formats.
// Naive datetimes without an explicit offset are interpreted in Europe/London (GMT/BST)
// and returned normalized to UTC.
func ParseDateTimeUK(input string) (time.Time, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return time.Time{}, errors.New("datetime is required")
	}

	// First try formats with explicit timezone/offset.
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}

	// Next try common naive formats in Europe/London.
	naiveLayouts := []string{
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"02/01/2006 15:04",
	}
	for _, layout := range naiveLayouts {
		if t, err := time.ParseInLocation(layout, s, ukLocation); err == nil {
			return t.UTC(), nil
		}
	}

	return time.Time{}, fmt.Errorf("could not parse datetime %q (expected e.g. 2026-12-20T14:00 or 2026-12-20 14:00)", input)
}

// ParseDateBoundUK parses a YYYY-MM-DD date string in Europe/London as UTC.
// If endOfDay is true, returns 23:59:59.999999999 in Europe/London converted to UTC.
func ParseDateBoundUK(input string, endOfDay bool) (time.Time, error) {
	s := strings.TrimSpace(input)
	t, err := time.ParseInLocation("2006-01-02", s, ukLocation)
	if err != nil {
		return time.Time{}, fmt.Errorf("could not parse date %q (expected YYYY-MM-DD)", input)
	}
	if endOfDay {
		t = t.Add(24*time.Hour - time.Nanosecond)
	}
	return t.UTC(), nil
}

// FormatUK formats a timestamp for display in Europe/London local time (with GMT/BST zone).
func FormatUK(t time.Time) string {
	return t.In(ukLocation).Format("2006-01-02 15:04 MST")
}
