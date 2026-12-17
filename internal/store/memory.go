package store

import (
	"context"
	"sync"
	"time"

	"slacker/internal/model"
)

// MemoryStore is a thread-safe in-memory Store implementation for unit tests and local dev.
type MemoryStore struct {
	mu         sync.RWMutex
	interviews map[string]model.Interview
	outcomes   map[string]model.Outcome
}

// NewMemoryStore creates an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		interviews: make(map[string]model.Interview),
		outcomes:   make(map[string]model.Outcome),
	}
}

func (m *MemoryStore) CreateInterview(_ context.Context, iv model.Interview) (model.Interview, error) {
	if err := iv.Validate(); err != nil {
		return model.Interview{}, err
	}
	iv.ScheduledAt = iv.ScheduledAt.UTC()
	if iv.CreatedAt.IsZero() {
		iv.CreatedAt = time.Now().UTC()
	} else {
		iv.CreatedAt = iv.CreatedAt.UTC()
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.interviews[iv.ID]; exists {
		return model.Interview{}, ErrAlreadyExists
	}

	stored := cloneInterview(iv)
	m.interviews[iv.ID] = stored
	return cloneInterview(stored), nil
}

func (m *MemoryStore) GetInterview(_ context.Context, id string) (model.InterviewWithOutcome, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	iv, ok := m.interviews[id]
	if !ok {
		return model.InterviewWithOutcome{}, ErrNotFound
	}
	res := model.InterviewWithOutcome{
		Interview: cloneInterview(iv),
	}
	if out, hasOut := m.outcomes[id]; hasOut {
		outCopy := out
		res.Outcome = &outCopy
	}
	return res, nil
}

func (m *MemoryStore) ListInterviews(_ context.Context, filter model.ListFilter) ([]model.InterviewWithOutcome, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var results []model.InterviewWithOutcome
	for id, iv := range m.interviews {
		item := model.InterviewWithOutcome{
			Interview: cloneInterview(iv),
		}
		if out, hasOut := m.outcomes[id]; hasOut {
			outCopy := out
			item.Outcome = &outCopy
		}
		if MatchesFilter(item, filter) {
			results = append(results, item)
		}
	}
	SortInterviews(results)
	return results, nil
}

func (m *MemoryStore) CancelInterview(_ context.Context, id string, deletedByUserID string, deletedAt time.Time) (model.Interview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	iv, ok := m.interviews[id]
	if !ok {
		return model.Interview{}, ErrNotFound
	}
	if iv.Status == model.StatusCancelled {
		return model.Interview{}, ErrAlreadyCancelled
	}

	ts := deletedAt.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	iv.Status = model.StatusCancelled
	iv.DeletedAt = &ts
	iv.DeletedByUserID = deletedByUserID
	m.interviews[id] = iv
	return cloneInterview(iv), nil
}

func (m *MemoryStore) PutOutcome(_ context.Context, outcome model.Outcome) (model.Outcome, error) {
	if err := outcome.Validate(); err != nil {
		return model.Outcome{}, err
	}
	if outcome.RecordedAt.IsZero() {
		outcome.RecordedAt = time.Now().UTC()
	} else {
		outcome.RecordedAt = outcome.RecordedAt.UTC()
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.interviews[outcome.InterviewID]; !exists {
		return model.Outcome{}, ErrNotFound
	}
	m.outcomes[outcome.InterviewID] = outcome
	return outcome, nil
}

func cloneInterview(iv model.Interview) model.Interview {
	cp := iv
	if iv.Interviewers != nil {
		cp.Interviewers = make([]model.Interviewer, len(iv.Interviewers))
		copy(cp.Interviewers, iv.Interviewers)
	}
	if iv.DeletedAt != nil {
		t := *iv.DeletedAt
		cp.DeletedAt = &t
	}
	return cp
}
