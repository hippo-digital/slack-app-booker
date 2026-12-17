package store

import (
	"context"
	"encoding/csv"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"slacker/internal/model"
)

func seedStore(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()

	bookings := []model.Interview{
		{
			ID:                "bk_00000001",
			CandidateInitials: "JD",
			ScheduledAt:       time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
			Interviewers: []model.Interviewer{
				{UserID: "U1", Username: "alice"},
				{UserID: "U2", Username: "bob"},
			},
			CreatedAt:         time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
			CreatedByUserID:   "U9",
			CreatedByUsername: "recruiter",
			SourceChannelID:   "C_ENG",
			SourceChannelName: "eng-hiring",
		},
		{
			ID:                "bk_00000002",
			CandidateInitials: "AS",
			ScheduledAt:       time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC),
			Interviewers: []model.Interviewer{
				{UserID: "U1", Username: "alice"},
			},
			CreatedAt:         time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC),
			CreatedByUserID:   "U9",
			CreatedByUsername: "recruiter",
			SourceChannelID:   "C_ENG",
			SourceChannelName: "eng-hiring",
		},
		{
			ID:                "bk_00000003",
			CandidateInitials: "MK",
			ScheduledAt:       time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC),
			Interviewers: []model.Interviewer{
				{UserID: "U2", Username: "bob"},
			},
			CreatedAt:         time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC),
			CreatedByUserID:   "U8",
			CreatedByUsername: "lead",
			SourceChannelID:   "C_DATA",
			SourceChannelName: "data-hiring",
		},
	}

	for _, b := range bookings {
		if _, err := s.CreateInterview(ctx, b); err != nil {
			t.Fatalf("CreateInterview(%s): %v", b.ID, err)
		}
	}

	outcomes := []model.Outcome{
		{
			InterviewID:        "bk_00000001",
			Outcome:            model.OutcomePass,
			Notes:              "Strong Go & systems",
			RecordedAt:         time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
			RecordedByUserID:   "U1",
			RecordedByUsername: "alice",
			SourceChannelID:    "C_ENG",
		},
		{
			InterviewID:        "bk_00000002",
			Outcome:            model.OutcomeFail,
			Notes:              "Needs more backend depth",
			RecordedAt:         time.Date(2026, 12, 12, 17, 0, 0, 0, time.UTC),
			RecordedByUserID:   "U1",
			RecordedByUsername: "alice",
			SourceChannelID:    "C_ENG",
		},
	}
	for _, o := range outcomes {
		if _, err := s.PutOutcome(ctx, o); err != nil {
			t.Fatalf("PutOutcome(%s): %v", o.InterviewID, err)
		}
	}
}

func TestMemoryStoreCRUDAndFiltering(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	seedStore(t, s)

	// Duplicate ID rejected
	_, err := s.CreateInterview(ctx, model.Interview{
		ID:                "bk_00000001",
		CandidateInitials: "ZZ",
		ScheduledAt:       time.Now().UTC(),
		Interviewers:      []model.Interviewer{{UserID: "U1", Username: "alice"}},
		CreatedByUserID:   "U9",
		SourceChannelID:   "C_ENG",
	})
	if !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}

	// GetInterview includes outcome
	got, err := s.GetInterview(ctx, "bk_00000001")
	if err != nil {
		t.Fatalf("GetInterview: %v", err)
	}
	if got.Outcome == nil || got.Outcome.Outcome != model.OutcomePass {
		t.Fatalf("expected pass outcome, got %+v", got.Outcome)
	}

	// Filter by interviewer username
	aliceList, err := s.ListInterviews(ctx, model.ListFilter{InterviewerUsername: "@alice"})
	if err != nil {
		t.Fatalf("ListInterviews(alice): %v", err)
	}
	if len(aliceList) != 2 {
		t.Fatalf("expected 2 interviews for alice, got %d", len(aliceList))
	}

	// Filter by outcome = pending
	pending, err := s.ListInterviews(ctx, model.ListFilter{Outcome: "pending"})
	if err != nil {
		t.Fatalf("ListInterviews(pending): %v", err)
	}
	if len(pending) != 1 || pending[0].ID != "bk_00000003" {
		t.Fatalf("expected bk_00000003 pending, got %+v", pending)
	}

	// Filter by date range
	from := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	inRange, err := s.ListInterviews(ctx, model.ListFilter{From: &from, To: &to})
	if err != nil {
		t.Fatalf("ListInterviews(range): %v", err)
	}
	if len(inRange) != 1 || inRange[0].ID != "bk_00000002" {
		t.Fatalf("expected bk_00000002 in range, got %+v", inRange)
	}

	// Cancel interview hides it from default list, but keeps it when IncludeCancelled=true
	cancelled, err := s.CancelInterview(ctx, "bk_00000003", "U8", time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("CancelInterview: %v", err)
	}
	if cancelled.Status != model.StatusCancelled || cancelled.DeletedAt == nil {
		t.Fatalf("expected cancelled status and deleted_at, got %+v", cancelled)
	}
	if _, err := s.CancelInterview(ctx, "bk_00000003", "U8", time.Now()); !errors.Is(err, ErrAlreadyCancelled) {
		t.Fatalf("expected ErrAlreadyCancelled, got %v", err)
	}

	active, _ := s.ListInterviews(ctx, model.ListFilter{})
	if len(active) != 2 {
		t.Fatalf("expected 2 active interviews after cancel, got %d", len(active))
	}
	all, _ := s.ListInterviews(ctx, model.ListFilter{IncludeCancelled: true})
	if len(all) != 3 {
		t.Fatalf("expected 3 total interviews with IncludeCancelled, got %d", len(all))
	}
}

func TestComputeInterviewerStatsAndCSV(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	seedStore(t, s)

	items, err := s.ListInterviews(ctx, model.ListFilter{})
	if err != nil {
		t.Fatalf("ListInterviews: %v", err)
	}

	stats := ComputeInterviewerStats(items, model.ListFilter{})
	if len(stats) != 2 {
		t.Fatalf("expected 2 interviewers in stats, got %d", len(stats))
	}
	// Sorted by TotalCompleted desc: alice (2 completed: 1 pass, 1 fail -> 50.0%), bob (1 completed: 1 pass -> 100.0%, 1 pending)
	if stats[0].Username != "alice" || stats[0].TotalCompleted != 2 || stats[0].Passes != 1 || stats[0].Fails != 1 || stats[0].PassRatePct != 50.0 {
		t.Fatalf("unexpected alice stats: %+v", stats[0])
	}
	if stats[1].Username != "bob" || stats[1].TotalCompleted != 1 || stats[1].Passes != 1 || stats[1].Pending != 1 || stats[1].PassRatePct != 100.0 {
		t.Fatalf("unexpected bob stats: %+v", stats[1])
	}

	// CSV without audit columns
	csvBytes, err := InterviewsToCSV(items, false)
	if err != nil {
		t.Fatalf("InterviewsToCSV: %v", err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(csvBytes))).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(rows) != 4 { // header + 3 interviews
		t.Fatalf("expected 4 csv rows, got %d", len(rows))
	}
	if len(rows[0]) != 8 {
		t.Fatalf("expected 8 columns without audit, got %d", len(rows[0]))
	}

	// CSV with audit columns
	auditBytes, err := InterviewsToCSV(items, true)
	if err != nil {
		t.Fatalf("InterviewsToCSV(audit): %v", err)
	}
	auditRows, err := csv.NewReader(strings.NewReader(string(auditBytes))).ReadAll()
	if err != nil {
		t.Fatalf("parse audit csv: %v", err)
	}
	if len(auditRows[0]) != 13 {
		t.Fatalf("expected 13 columns with audit, got %d", len(auditRows[0]))
	}
	if auditRows[1][12] != "eng-hiring" {
		t.Fatalf("expected source_channel_name eng-hiring, got %q", auditRows[1][12])
	}

	// Stats CSV
	statsCSV, err := StatsToCSV(stats)
	if err != nil {
		t.Fatalf("StatsToCSV: %v", err)
	}
	statsRows, err := csv.NewReader(strings.NewReader(string(statsCSV))).ReadAll()
	if err != nil {
		t.Fatalf("parse stats csv: %v", err)
	}
	if len(statsRows) != 3 { // header + 2 interviewers
		t.Fatalf("expected 3 stats csv rows, got %d", len(statsRows))
	}
}

// fakeDynamo is a minimal in-memory DynamoAPI implementation for testing DynamoStore marshaling & logic.
type fakeDynamo struct {
	tables map[string]map[string]map[string]types.AttributeValue
}

func newFakeDynamo() *fakeDynamo {
	return &fakeDynamo{
		tables: map[string]map[string]map[string]types.AttributeValue{
			"booker_interviews": {},
			"booker_outcomes":   {},
		},
	}
}

func (f *fakeDynamo) keyAttr(table string) string {
	if table == "booker_outcomes" {
		return "interview_id"
	}
	return "id"
}

func (f *fakeDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	table := *in.TableName
	pk := in.Item[f.keyAttr(table)].(*types.AttributeValueMemberS).Value
	if in.ConditionExpression != nil && strings.Contains(*in.ConditionExpression, "attribute_not_exists") {
		if _, exists := f.tables[table][pk]; exists {
			return nil, &types.ConditionalCheckFailedException{}
		}
	}
	f.tables[table][pk] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (f *fakeDynamo) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	table := *in.TableName
	pk := in.Key[f.keyAttr(table)].(*types.AttributeValueMemberS).Value
	item := f.tables[table][pk]
	return &dynamodb.GetItemOutput{Item: item}, nil
}

func (f *fakeDynamo) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	table := *in.TableName
	pk := in.Key[f.keyAttr(table)].(*types.AttributeValueMemberS).Value
	item, ok := f.tables[table][pk]
	if !ok {
		return nil, &types.ConditionalCheckFailedException{}
	}
	if st, ok := item["status"].(*types.AttributeValueMemberS); ok && st.Value == string(model.StatusCancelled) {
		return nil, &types.ConditionalCheckFailedException{}
	}
	item["status"] = in.ExpressionAttributeValues[":cancelled"]
	item["deleted_at"] = in.ExpressionAttributeValues[":delAt"]
	item["deleted_by_user_id"] = in.ExpressionAttributeValues[":delBy"]
	return &dynamodb.UpdateItemOutput{Attributes: item}, nil
}

func (f *fakeDynamo) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	table := *in.TableName
	wantCh := in.ExpressionAttributeValues[":ch"].(*types.AttributeValueMemberS).Value
	var items []map[string]types.AttributeValue
	for _, it := range f.tables[table] {
		if ch, ok := it["source_channel_id"].(*types.AttributeValueMemberS); ok && ch.Value == wantCh {
			items = append(items, it)
		}
	}
	return &dynamodb.QueryOutput{Items: items}, nil
}

func (f *fakeDynamo) Scan(_ context.Context, in *dynamodb.ScanInput, _ ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error) {
	table := *in.TableName
	var items []map[string]types.AttributeValue
	for _, it := range f.tables[table] {
		items = append(items, it)
	}
	return &dynamodb.ScanOutput{Items: items}, nil
}

func TestDynamoStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	ds := NewDynamoStore(newFakeDynamo(), "booker_interviews", "booker_outcomes")
	seedStore(t, ds)

	// Channel-scoped query uses GSI path
	eng, err := ds.ListInterviews(ctx, model.ListFilter{SourceChannelID: "C_ENG"})
	if err != nil {
		t.Fatalf("DynamoStore ListInterviews(C_ENG): %v", err)
	}
	if len(eng) != 2 {
		t.Fatalf("expected 2 interviews in C_ENG, got %d", len(eng))
	}

	// Cancel & verify
	cancelled, err := ds.CancelInterview(ctx, "bk_00000003", "U8", time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("DynamoStore CancelInterview: %v", err)
	}
	if cancelled.Status != model.StatusCancelled {
		t.Fatalf("expected cancelled, got %s", cancelled.Status)
	}
	if _, err := ds.CancelInterview(ctx, "bk_00000003", "U8", time.Now()); !errors.Is(err, ErrAlreadyCancelled) {
		t.Fatalf("expected ErrAlreadyCancelled, got %v", err)
	}
}
