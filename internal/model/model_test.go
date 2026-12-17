package model

import (
	"strings"
	"testing"
	"time"
)

func TestNewBookingID(t *testing.T) {
	id1, err := NewBookingID()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	id2, err := NewBookingID()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(id1, "bk_") || len(id1) != 11 {
		t.Fatalf("unexpected id format: %q", id1)
	}
	if id1 == id2 {
		t.Fatalf("expected unique ids, got %q twice", id1)
	}
}

func TestNormalizeInitials(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"jd", "JD", false},
		{"  aBc ", "ABC", false},
		{"", "", true},
		{"ABCDEFG", "", true},
		{"J1", "", true},
		{"J.D.", "", true},
	}
	for _, tc := range tests {
		got, err := NormalizeInitials(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeInitials(%q): expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeInitials(%q): unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("NormalizeInitials(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseDateTimeUK(t *testing.T) {
	// Winter (GMT = UTC+0)
	winter, err := ParseDateTimeUK("2026-12-20T14:00")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if winter.Location() != time.UTC {
		t.Fatalf("expected UTC location, got %v", winter.Location())
	}
	if winter.Format(time.RFC3339) != "2026-12-20T14:00:00Z" {
		t.Fatalf("winter got %s, want 2026-12-20T14:00:00Z", winter.Format(time.RFC3339))
	}

	// Summer (BST = UTC+1) -> 14:00 UK should become 13:00 UTC
	summer, err := ParseDateTimeUK("2026-07-15 14:00")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summer.Format(time.RFC3339) != "2026-07-15T13:00:00Z" {
		t.Fatalf("summer got %s, want 2026-07-15T13:00:00Z", summer.Format(time.RFC3339))
	}

	// Explicit RFC3339 offset
	explicit, err := ParseDateTimeUK("2026-07-15T14:00:00+02:00")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if explicit.Format(time.RFC3339) != "2026-07-15T12:00:00Z" {
		t.Fatalf("explicit got %s, want 2026-07-15T12:00:00Z", explicit.Format(time.RFC3339))
	}

	if _, err := ParseDateTimeUK("not-a-date"); err == nil {
		t.Fatal("expected error for invalid date")
	}
}

func TestParseOutcome(t *testing.T) {
	for _, valid := range []string{"pass", "FAIL", " no_show ", "withdrew", "cancelled"} {
		if _, err := ParseOutcome(valid); err != nil {
			t.Errorf("ParseOutcome(%q) unexpected error: %v", valid, err)
		}
	}
	if _, err := ParseOutcome("maybe"); err == nil {
		t.Error("expected error for invalid outcome")
	}
}

func TestInterviewValidate(t *testing.T) {
	valid := Interview{
		ID:                "bk_12345678",
		CandidateInitials: "jd",
		ScheduledAt:       time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC),
		Interviewers: []Interviewer{
			{UserID: "U1", Username: "alice"},
		},
		CreatedByUserID: "U9",
		SourceChannelID: "C1",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid interview, got %v", err)
	}
	if valid.CandidateInitials != "JD" {
		t.Fatalf("expected normalized initials JD, got %q", valid.CandidateInitials)
	}
	if valid.Status != StatusScheduled {
		t.Fatalf("expected default status scheduled, got %q", valid.Status)
	}

	dup := valid
	dup.Interviewers = []Interviewer{
		{UserID: "U1", Username: "alice"},
		{UserID: "U1", Username: "alice"},
	}
	if err := dup.Validate(); err == nil {
		t.Fatal("expected error for duplicate interviewer")
	}
}
