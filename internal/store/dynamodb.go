package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"slacker/internal/model"
)

const (
	// ChannelScheduledIndex is the GSI on booker_interviews (PK: source_channel_id, SK: scheduled_at).
	ChannelScheduledIndex = "gsi_channel_scheduled"
)

// DynamoAPI defines the subset of the AWS DynamoDB client used by DynamoStore.
type DynamoAPI interface {
	PutItem(ctx context.Context, params *dynamodb.PutItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, params *dynamodb.GetItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	UpdateItem(ctx context.Context, params *dynamodb.UpdateItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	Query(ctx context.Context, params *dynamodb.QueryInput, optFns ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	Scan(ctx context.Context, params *dynamodb.ScanInput, optFns ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
}

// DynamoStore implements Store backed by two DynamoDB tables: interviews and outcomes.
type DynamoStore struct {
	client          DynamoAPI
	interviewsTable string
	outcomesTable   string
}

// NewDynamoStore constructs a DynamoStore with the given client and table names.
func NewDynamoStore(client DynamoAPI, interviewsTable, outcomesTable string) *DynamoStore {
	return &DynamoStore{
		client:          client,
		interviewsTable: interviewsTable,
		outcomesTable:   outcomesTable,
	}
}

type interviewRecord struct {
	ID                string                `dynamodbav:"id"`
	CandidateInitials string                `dynamodbav:"candidate_initials"`
	ScheduledAt       string                `dynamodbav:"scheduled_at"` // RFC3339 UTC for lexicographical sorting
	Interviewers      []model.Interviewer   `dynamodbav:"interviewers"`
	InterviewerIDs    []string              `dynamodbav:"interviewer_ids,stringset,omitempty"`
	Status            model.InterviewStatus `dynamodbav:"status"`
	CreatedAt         string                `dynamodbav:"created_at"`
	CreatedByUserID   string                `dynamodbav:"created_by_user_id"`
	CreatedByUsername string                `dynamodbav:"created_by_username"`
	SourceChannelID   string                `dynamodbav:"source_channel_id"`
	SourceChannelName string                `dynamodbav:"source_channel_name"`
	DeletedAt         string                `dynamodbav:"deleted_at,omitempty"`
	DeletedByUserID   string                `dynamodbav:"deleted_by_user_id,omitempty"`
}

type outcomeRecord struct {
	InterviewID        string             `dynamodbav:"interview_id"`
	Outcome            model.OutcomeValue `dynamodbav:"outcome"`
	Notes              string             `dynamodbav:"notes,omitempty"`
	RecordedAt         string             `dynamodbav:"recorded_at"`
	RecordedByUserID   string             `dynamodbav:"recorded_by_user_id"`
	RecordedByUsername string             `dynamodbav:"recorded_by_username"`
	SourceChannelID    string             `dynamodbav:"source_channel_id"`
}

func toInterviewRecord(iv model.Interview) interviewRecord {
	ids := make([]string, 0, len(iv.Interviewers))
	for _, u := range iv.Interviewers {
		ids = append(ids, u.UserID)
	}
	rec := interviewRecord{
		ID:                iv.ID,
		CandidateInitials: iv.CandidateInitials,
		ScheduledAt:       iv.ScheduledAt.UTC().Format(time.RFC3339),
		Interviewers:      iv.Interviewers,
		InterviewerIDs:    ids,
		Status:            iv.Status,
		CreatedAt:         iv.CreatedAt.UTC().Format(time.RFC3339),
		CreatedByUserID:   iv.CreatedByUserID,
		CreatedByUsername: iv.CreatedByUsername,
		SourceChannelID:   iv.SourceChannelID,
		SourceChannelName: iv.SourceChannelName,
		DeletedByUserID:   iv.DeletedByUserID,
	}
	if iv.DeletedAt != nil {
		rec.DeletedAt = iv.DeletedAt.UTC().Format(time.RFC3339)
	}
	return rec
}

func fromInterviewRecord(rec interviewRecord) (model.Interview, error) {
	sched, err := time.Parse(time.RFC3339, rec.ScheduledAt)
	if err != nil {
		return model.Interview{}, fmt.Errorf("parse scheduled_at %q: %w", rec.ScheduledAt, err)
	}
	created, err := time.Parse(time.RFC3339, rec.CreatedAt)
	if err != nil {
		return model.Interview{}, fmt.Errorf("parse created_at %q: %w", rec.CreatedAt, err)
	}
	iv := model.Interview{
		ID:                rec.ID,
		CandidateInitials: rec.CandidateInitials,
		ScheduledAt:       sched.UTC(),
		Interviewers:      rec.Interviewers,
		Status:            rec.Status,
		CreatedAt:         created.UTC(),
		CreatedByUserID:   rec.CreatedByUserID,
		CreatedByUsername: rec.CreatedByUsername,
		SourceChannelID:   rec.SourceChannelID,
		SourceChannelName: rec.SourceChannelName,
		DeletedByUserID:   rec.DeletedByUserID,
	}
	if rec.DeletedAt != "" {
		del, err := time.Parse(time.RFC3339, rec.DeletedAt)
		if err != nil {
			return model.Interview{}, fmt.Errorf("parse deleted_at %q: %w", rec.DeletedAt, err)
		}
		delUTC := del.UTC()
		iv.DeletedAt = &delUTC
	}
	return iv, nil
}

func toOutcomeRecord(o model.Outcome) outcomeRecord {
	return outcomeRecord{
		InterviewID:        o.InterviewID,
		Outcome:            o.Outcome,
		Notes:              o.Notes,
		RecordedAt:         o.RecordedAt.UTC().Format(time.RFC3339),
		RecordedByUserID:   o.RecordedByUserID,
		RecordedByUsername: o.RecordedByUsername,
		SourceChannelID:    o.SourceChannelID,
	}
}

func fromOutcomeRecord(rec outcomeRecord) (model.Outcome, error) {
	recorded, err := time.Parse(time.RFC3339, rec.RecordedAt)
	if err != nil {
		return model.Outcome{}, fmt.Errorf("parse recorded_at %q: %w", rec.RecordedAt, err)
	}
	return model.Outcome{
		InterviewID:        rec.InterviewID,
		Outcome:            rec.Outcome,
		Notes:              rec.Notes,
		RecordedAt:         recorded.UTC(),
		RecordedByUserID:   rec.RecordedByUserID,
		RecordedByUsername: rec.RecordedByUsername,
		SourceChannelID:    rec.SourceChannelID,
	}, nil
}

func (d *DynamoStore) CreateInterview(ctx context.Context, iv model.Interview) (model.Interview, error) {
	if err := iv.Validate(); err != nil {
		return model.Interview{}, err
	}
	iv.ScheduledAt = iv.ScheduledAt.UTC().Truncate(time.Second)
	if iv.CreatedAt.IsZero() {
		iv.CreatedAt = time.Now().UTC().Truncate(time.Second)
	} else {
		iv.CreatedAt = iv.CreatedAt.UTC().Truncate(time.Second)
	}

	av, err := attributevalue.MarshalMap(toInterviewRecord(iv))
	if err != nil {
		return model.Interview{}, fmt.Errorf("marshal interview: %w", err)
	}

	_, err = d.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(d.interviewsTable),
		Item:                av,
		ConditionExpression: aws.String("attribute_not_exists(id)"),
	})
	if err != nil {
		var cfe *types.ConditionalCheckFailedException
		if errors.As(err, &cfe) {
			return model.Interview{}, ErrAlreadyExists
		}
		return model.Interview{}, fmt.Errorf("put interview: %w", err)
	}
	return iv, nil
}

func (d *DynamoStore) GetInterview(ctx context.Context, id string) (model.InterviewWithOutcome, error) {
	out, err := d.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(d.interviewsTable),
		Key: map[string]types.AttributeValue{
			"id": &types.AttributeValueMemberS{Value: id},
		},
	})
	if err != nil {
		return model.InterviewWithOutcome{}, fmt.Errorf("get interview %s: %w", id, err)
	}
	if len(out.Item) == 0 {
		return model.InterviewWithOutcome{}, ErrNotFound
	}

	var rec interviewRecord
	if err := attributevalue.UnmarshalMap(out.Item, &rec); err != nil {
		return model.InterviewWithOutcome{}, fmt.Errorf("unmarshal interview %s: %w", id, err)
	}
	iv, err := fromInterviewRecord(rec)
	if err != nil {
		return model.InterviewWithOutcome{}, err
	}

	res := model.InterviewWithOutcome{Interview: iv}

	outcomeOut, err := d.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(d.outcomesTable),
		Key: map[string]types.AttributeValue{
			"interview_id": &types.AttributeValueMemberS{Value: id},
		},
	})
	if err != nil {
		return model.InterviewWithOutcome{}, fmt.Errorf("get outcome %s: %w", id, err)
	}
	if len(outcomeOut.Item) > 0 {
		var oRec outcomeRecord
		if err := attributevalue.UnmarshalMap(outcomeOut.Item, &oRec); err != nil {
			return model.InterviewWithOutcome{}, fmt.Errorf("unmarshal outcome %s: %w", id, err)
		}
		o, err := fromOutcomeRecord(oRec)
		if err != nil {
			return model.InterviewWithOutcome{}, err
		}
		res.Outcome = &o
	}

	return res, nil
}

func (d *DynamoStore) CancelInterview(ctx context.Context, id string, deletedByUserID string, deletedAt time.Time) (model.Interview, error) {
	ts := deletedAt.UTC().Truncate(time.Second)
	if ts.IsZero() {
		ts = time.Now().UTC().Truncate(time.Second)
	}

	out, err := d.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(d.interviewsTable),
		Key: map[string]types.AttributeValue{
			"id": &types.AttributeValueMemberS{Value: id},
		},
		UpdateExpression:    aws.String("SET #st = :cancelled, deleted_at = :delAt, deleted_by_user_id = :delBy"),
		ConditionExpression: aws.String("attribute_exists(id) AND #st <> :cancelled"),
		ExpressionAttributeNames: map[string]string{
			"#st": "status",
		},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":cancelled": &types.AttributeValueMemberS{Value: string(model.StatusCancelled)},
			":delAt":     &types.AttributeValueMemberS{Value: ts.Format(time.RFC3339)},
			":delBy":     &types.AttributeValueMemberS{Value: deletedByUserID},
		},
		ReturnValues: types.ReturnValueAllNew,
	})
	if err != nil {
		var cfe *types.ConditionalCheckFailedException
		if errors.As(err, &cfe) {
			// Distinguish between not found and already cancelled.
			existing, getErr := d.GetInterview(ctx, id)
			if errors.Is(getErr, ErrNotFound) {
				return model.Interview{}, ErrNotFound
			}
			if getErr == nil && existing.Status == model.StatusCancelled {
				return model.Interview{}, ErrAlreadyCancelled
			}
			return model.Interview{}, ErrNotFound
		}
		return model.Interview{}, fmt.Errorf("cancel interview %s: %w", id, err)
	}

	var rec interviewRecord
	if err := attributevalue.UnmarshalMap(out.Attributes, &rec); err != nil {
		return model.Interview{}, fmt.Errorf("unmarshal cancelled interview %s: %w", id, err)
	}
	return fromInterviewRecord(rec)
}

func (d *DynamoStore) PutOutcome(ctx context.Context, outcome model.Outcome) (model.Outcome, error) {
	if err := outcome.Validate(); err != nil {
		return model.Outcome{}, err
	}
	if outcome.RecordedAt.IsZero() {
		outcome.RecordedAt = time.Now().UTC().Truncate(time.Second)
	} else {
		outcome.RecordedAt = outcome.RecordedAt.UTC().Truncate(time.Second)
	}

	// Ensure the referenced interview exists.
	existing, err := d.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(d.interviewsTable),
		Key: map[string]types.AttributeValue{
			"id": &types.AttributeValueMemberS{Value: outcome.InterviewID},
		},
		ProjectionExpression: aws.String("id"),
	})
	if err != nil {
		return model.Outcome{}, fmt.Errorf("check interview %s: %w", outcome.InterviewID, err)
	}
	if len(existing.Item) == 0 {
		return model.Outcome{}, ErrNotFound
	}

	av, err := attributevalue.MarshalMap(toOutcomeRecord(outcome))
	if err != nil {
		return model.Outcome{}, fmt.Errorf("marshal outcome: %w", err)
	}

	_, err = d.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(d.outcomesTable),
		Item:      av,
	})
	if err != nil {
		return model.Outcome{}, fmt.Errorf("put outcome %s: %w", outcome.InterviewID, err)
	}
	return outcome, nil
}

func (d *DynamoStore) ListInterviews(ctx context.Context, filter model.ListFilter) ([]model.InterviewWithOutcome, error) {
	interviews, err := d.fetchInterviews(ctx, filter)
	if err != nil {
		return nil, err
	}
	if len(interviews) == 0 {
		return nil, nil
	}

	outcomesByID, err := d.fetchAllOutcomes(ctx)
	if err != nil {
		return nil, err
	}

	var results []model.InterviewWithOutcome
	for _, iv := range interviews {
		item := model.InterviewWithOutcome{Interview: iv}
		if o, ok := outcomesByID[iv.ID]; ok {
			oCopy := o
			item.Outcome = &oCopy
		}
		if MatchesFilter(item, filter) {
			results = append(results, item)
		}
	}
	SortInterviews(results)
	return results, nil
}

func (d *DynamoStore) fetchInterviews(ctx context.Context, filter model.ListFilter) ([]model.Interview, error) {
	var all []model.Interview

	if filter.SourceChannelID != "" {
		// Use the per-channel GSI for efficient workstream queries.
		keyExpr := "source_channel_id = :ch"
		exprVals := map[string]types.AttributeValue{
			":ch": &types.AttributeValueMemberS{Value: filter.SourceChannelID},
		}
		if filter.From != nil && filter.To != nil {
			keyExpr += " AND scheduled_at BETWEEN :from AND :to"
			exprVals[":from"] = &types.AttributeValueMemberS{Value: filter.From.UTC().Format(time.RFC3339)}
			exprVals[":to"] = &types.AttributeValueMemberS{Value: filter.To.UTC().Format(time.RFC3339)}
		} else if filter.From != nil {
			keyExpr += " AND scheduled_at >= :from"
			exprVals[":from"] = &types.AttributeValueMemberS{Value: filter.From.UTC().Format(time.RFC3339)}
		} else if filter.To != nil {
			keyExpr += " AND scheduled_at <= :to"
			exprVals[":to"] = &types.AttributeValueMemberS{Value: filter.To.UTC().Format(time.RFC3339)}
		}

		var lastKey map[string]types.AttributeValue
		for {
			out, err := d.client.Query(ctx, &dynamodb.QueryInput{
				TableName:                 aws.String(d.interviewsTable),
				IndexName:                 aws.String(ChannelScheduledIndex),
				KeyConditionExpression:    aws.String(keyExpr),
				ExpressionAttributeValues: exprVals,
				ExclusiveStartKey:         lastKey,
			})
			if err != nil {
				return nil, fmt.Errorf("query interviews: %w", err)
			}
			for _, raw := range out.Items {
				var rec interviewRecord
				if err := attributevalue.UnmarshalMap(raw, &rec); err != nil {
					return nil, fmt.Errorf("unmarshal interview: %w", err)
				}
				iv, err := fromInterviewRecord(rec)
				if err != nil {
					return nil, err
				}
				all = append(all, iv)
			}
			if len(out.LastEvaluatedKey) == 0 {
				break
			}
			lastKey = out.LastEvaluatedKey
		}
		return all, nil
	}

	// Cross-channel list: paginated scan.
	var lastKey map[string]types.AttributeValue
	for {
		out, err := d.client.Scan(ctx, &dynamodb.ScanInput{
			TableName:         aws.String(d.interviewsTable),
			ExclusiveStartKey: lastKey,
		})
		if err != nil {
			return nil, fmt.Errorf("scan interviews: %w", err)
		}
		for _, raw := range out.Items {
			var rec interviewRecord
			if err := attributevalue.UnmarshalMap(raw, &rec); err != nil {
				return nil, fmt.Errorf("unmarshal interview: %w", err)
			}
			iv, err := fromInterviewRecord(rec)
			if err != nil {
				return nil, err
			}
			all = append(all, iv)
		}
		if len(out.LastEvaluatedKey) == 0 {
			break
		}
		lastKey = out.LastEvaluatedKey
	}
	return all, nil
}

func (d *DynamoStore) fetchAllOutcomes(ctx context.Context) (map[string]model.Outcome, error) {
	outcomes := make(map[string]model.Outcome)
	var lastKey map[string]types.AttributeValue

	for {
		out, err := d.client.Scan(ctx, &dynamodb.ScanInput{
			TableName:         aws.String(d.outcomesTable),
			ExclusiveStartKey: lastKey,
		})
		if err != nil {
			return nil, fmt.Errorf("scan outcomes: %w", err)
		}
		for _, raw := range out.Items {
			var rec outcomeRecord
			if err := attributevalue.UnmarshalMap(raw, &rec); err != nil {
				return nil, fmt.Errorf("unmarshal outcome: %w", err)
			}
			o, err := fromOutcomeRecord(rec)
			if err != nil {
				return nil, err
			}
			outcomes[o.InterviewID] = o
		}
		if len(out.LastEvaluatedKey) == 0 {
			break
		}
		lastKey = out.LastEvaluatedKey
	}
	return outcomes, nil
}
