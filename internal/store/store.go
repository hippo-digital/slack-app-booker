package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"slacker/internal/model"
)

var (
	// ErrNotFound is returned when a requested interview or outcome does not exist.
	ErrNotFound = errors.New("not found")
	// ErrAlreadyExists is returned when creating an interview with an existing ID.
	ErrAlreadyExists = errors.New("already exists")
	// ErrAlreadyCancelled is returned when cancelling an interview that is already cancelled.
	ErrAlreadyCancelled = errors.New("already cancelled")
)

// Store defines the persistence contract for interview bookings and outcomes.
type Store interface {
	CreateInterview(ctx context.Context, iv model.Interview) (model.Interview, error)
	GetInterview(ctx context.Context, id string) (model.InterviewWithOutcome, error)
	ListInterviews(ctx context.Context, filter model.ListFilter) ([]model.InterviewWithOutcome, error)
	CancelInterview(ctx context.Context, id string, deletedByUserID string, deletedAt time.Time) (model.Interview, error)
	PutOutcome(ctx context.Context, outcome model.Outcome) (model.Outcome, error)
}

// MatchesFilter evaluates whether an InterviewWithOutcome satisfies all criteria in filter.
func MatchesFilter(item model.InterviewWithOutcome, filter model.ListFilter) bool {
	if !filter.IncludeCancelled && item.Status == model.StatusCancelled {
		return false
	}

	if filter.SourceChannelID != "" && item.SourceChannelID != filter.SourceChannelID {
		return false
	}

	if filter.CandidateInitials != "" {
		want := strings.ToUpper(strings.TrimSpace(filter.CandidateInitials))
		if strings.ToUpper(item.CandidateInitials) != want {
			return false
		}
	}

	if filter.From != nil && item.ScheduledAt.Before(*filter.From) {
		return false
	}
	if filter.To != nil && item.ScheduledAt.After(*filter.To) {
		return false
	}

	if filter.InterviewerUserID != "" || filter.InterviewerUsername != "" {
		wantID := strings.TrimSpace(filter.InterviewerUserID)
		wantName := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(filter.InterviewerUsername), "@"))
		matched := false
		for _, iv := range item.Interviewers {
			if wantID != "" && iv.UserID == wantID {
				matched = true
				break
			}
			if wantName != "" && strings.ToLower(iv.Username) == wantName {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if filter.Outcome != "" {
		want := strings.ToLower(strings.TrimSpace(filter.Outcome))
		if want == "pending" {
			if item.Outcome != nil {
				return false
			}
		} else {
			if item.Outcome == nil || string(item.Outcome.Outcome) != want {
				return false
			}
		}
	}

	return true
}

// SortInterviews orders interviews chronologically by ScheduledAt ascending, then ID ascending.
func SortInterviews(items []model.InterviewWithOutcome) {
	sort.Slice(items, func(i, j int) bool {
		if !items[i].ScheduledAt.Equal(items[j].ScheduledAt) {
			return items[i].ScheduledAt.Before(items[j].ScheduledAt)
		}
		return items[i].ID < items[j].ID
	})
}
