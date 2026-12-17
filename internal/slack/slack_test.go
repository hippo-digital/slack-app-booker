package slack

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"

	"slacker/internal/model"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func jsonResp(status int, payload any) *http.Response {
	b, _ := json.Marshal(payload)
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(b)),
	}
}

func signForTest(secret string, ts int64, body []byte) http.Header {
	tsStr := strconv.FormatInt(ts, 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + tsStr + ":" + string(body)))
	h := make(http.Header)
	h.Set("X-Slack-Request-Timestamp", tsStr)
	h.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	return h
}

func TestVerifyRequest(t *testing.T) {
	secret := "test-signing-secret"
	body := []byte("command=%2Fbooker&text=help")
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	headers := signForTest(secret, now.Unix(), body)
	if err := VerifyRequest(secret, headers, body, now); err != nil {
		t.Fatalf("expected valid signature, got %v", err)
	}

	// Tampered body fails
	if err := VerifyRequest(secret, headers, []byte("command=%2Fbooker&text=evil"), now); err == nil {
		t.Fatal("expected error for tampered body")
	}

	// Expired timestamp fails (replay protection)
	oldHeaders := signForTest(secret, now.Add(-10*time.Minute).Unix(), body)
	if err := VerifyRequest(secret, oldHeaders, body, now); err == nil {
		t.Fatal("expected error for expired timestamp")
	}
}

func TestParseCommandText(t *testing.T) {
	// Book with escaped mentions and space-separated datetime
	cmd, err := ParseCommandText("<@U01|alice> <@U02|bob> jd 2026-07-15 14:00")
	if err != nil {
		t.Fatalf("parse book: %v", err)
	}
	if cmd.Action != ActionBook {
		t.Fatalf("expected ActionBook, got %s", cmd.Action)
	}
	if len(cmd.Interviewers) != 2 || cmd.Interviewers[0].UserID != "U01" || cmd.Interviewers[1].Username != "bob" {
		t.Fatalf("unexpected interviewers: %+v", cmd.Interviewers)
	}
	if cmd.CandidateInitials != "JD" {
		t.Fatalf("expected JD, got %q", cmd.CandidateInitials)
	}
	// 14:00 BST -> 13:00 UTC
	if cmd.ScheduledAt.Format(time.RFC3339) != "2026-07-15T13:00:00Z" {
		t.Fatalf("expected 2026-07-15T13:00:00Z, got %s", cmd.ScheduledAt.Format(time.RFC3339))
	}

	// List with flags
	listCmd, err := ParseCommandText("list --user <@U01|alice> --candidate as --from 2026-12-01 --to 2026-12-31 --outcome pass --csv --all-channels")
	if err != nil {
		t.Fatalf("parse list: %v", err)
	}
	if listCmd.Action != ActionList || !listCmd.CSV || !listCmd.AllChannels {
		t.Fatalf("unexpected list cmd: %+v", listCmd)
	}
	if listCmd.Filter.InterviewerUserID != "U01" || listCmd.Filter.CandidateInitials != "AS" || listCmd.Filter.Outcome != "pass" {
		t.Fatalf("unexpected list filter: %+v", listCmd.Filter)
	}

	// Remove
	rmCmd, err := ParseCommandText("remove bk_12345678")
	if err != nil {
		t.Fatalf("parse remove: %v", err)
	}
	if rmCmd.Action != ActionRemove || rmCmd.BookingID != "bk_12345678" {
		t.Fatalf("unexpected remove cmd: %+v", rmCmd)
	}

	// Outcome with multi-word notes
	outCmd, err := ParseCommandText("outcome bk_12345678 cancelled candidate rescheduled")
	if err != nil {
		t.Fatalf("parse outcome: %v", err)
	}
	if outCmd.Action != ActionOutcome || outCmd.OutcomeValue != model.OutcomeCancelled || outCmd.OutcomeNotes != "candidate rescheduled" {
		t.Fatalf("unexpected outcome cmd: %+v", outCmd)
	}

	// Empty -> Help
	helpCmd, err := ParseCommandText("")
	if err != nil || helpCmd.Action != ActionHelp {
		t.Fatalf("expected ActionHelp, got %+v err=%v", helpCmd, err)
	}
}

func TestWebClientUploadPrivateCSV(t *testing.T) {
	var uploadedBody string
	var completedChannel string

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/conversations.open":
				return jsonResp(http.StatusOK, map[string]any{
					"ok":      true,
					"channel": map[string]string{"id": "D999"},
				}), nil
			case "/api/files.getUploadURLExternal":
				return jsonResp(http.StatusOK, map[string]any{
					"ok":         true,
					"upload_url": "https://files.slack.test/upload-target",
					"file_id":    "F123",
				}), nil
			case "/upload-target":
				b, _ := io.ReadAll(r.Body)
				uploadedBody = string(b)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(bytes.NewReader(nil)),
				}, nil
			case "/api/files.completeUploadExternal":
				var req struct {
					ChannelID string `json:"channel_id"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				completedChannel = req.ChannelID
				return jsonResp(http.StatusOK, map[string]any{"ok": true}), nil
			default:
				t.Errorf("unexpected path: %s", r.URL.Path)
				return jsonResp(http.StatusNotFound, map[string]any{"ok": false}), nil
			}
		}),
	}

	client := &WebClient{
		BotToken:   "xoxb-test",
		BaseURL:    "https://slack.test/api",
		HTTPClient: httpClient,
	}

	csvData := []byte("id,candidate_initials\nbk_1,JD\n")
	if err := client.UploadPrivateCSV(context.Background(), "U01", "interviews.csv", "Interviews Export", csvData); err != nil {
		t.Fatalf("UploadPrivateCSV: %v", err)
	}
	if uploadedBody != string(csvData) {
		t.Fatalf("uploaded body mismatch: got %q, want %q", uploadedBody, string(csvData))
	}
	if completedChannel != "D999" {
		t.Fatalf("expected completion in DM channel D999, got %q", completedChannel)
	}
}
