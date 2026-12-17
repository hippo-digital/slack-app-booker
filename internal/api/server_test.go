package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"slacker/internal/slack"
	"slacker/internal/store"
)

type stubUploader struct {
	lastUserID   string
	lastFilename string
	lastData     []byte
}

func (u *stubUploader) UploadPrivateCSV(_ context.Context, userID, filename, _ string, data []byte) error {
	u.lastUserID = userID
	u.lastFilename = filename
	u.lastData = append([]byte(nil), data...)
	return nil
}

func signedSlackReq(t *testing.T, secret string, now time.Time, form url.Values) *http.Request {
	t.Helper()
	body := []byte(form.Encode())
	req := httptest.NewRequest(http.MethodPost, "/slack/commands", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	tsStr := strconv.FormatInt(now.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + tsStr + ":" + string(body)))
	req.Header.Set("X-Slack-Request-Timestamp", tsStr)
	req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

func TestSlackWorkflowEndToEnd(t *testing.T) {
	now := time.Date(2026, 12, 17, 13, 0, 0, 0, time.UTC)
	st := store.NewMemoryStore()
	up := &stubUploader{}
	srv := NewServer(st, up, Config{
		SlackSigningSecret: "secret123",
		SlackTeamID:        "T_WORKSPACE",
		APIToken:           "api-secret",
		Now:                func() time.Time { return now },
	})

	baseForm := func(text string) url.Values {
		v := url.Values{}
		v.Set("team_id", "T_WORKSPACE")
		v.Set("channel_id", "C_ENG")
		v.Set("channel_name", "eng-hiring")
		v.Set("user_id", "U_BOOKER")
		v.Set("user_name", "mike")
		v.Set("command", "/booker")
		v.Set("text", text)
		return v
	}

	// 1. Unauthorized without valid signature
	badReq := httptest.NewRequest(http.MethodPost, "/slack/commands", strings.NewReader(baseForm("help").Encode()))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, badReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unsigned request, got %d", rec.Code)
	}

	// 2. Wrong workspace rejected with 403
	wrongTeam := baseForm("help")
	wrongTeam.Set("team_id", "T_OTHER")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, signedSlackReq(t, "secret123", now, wrongTeam))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong team_id, got %d", rec.Code)
	}

	// 3. Book an interview -> in_channel with booking ID
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, signedSlackReq(t, "secret123", now, baseForm("<@U01|alice> <@U02|bob> JD 2026-12-20T14:00")))
	if rec.Code != http.StatusOK {
		t.Fatalf("book status = %d", rec.Code)
	}
	var bookResp slack.Response
	_ = json.NewDecoder(rec.Body).Decode(&bookResp)
	if bookResp.ResponseType != slack.ResponseTypeInChannel {
		t.Fatalf("expected in_channel for booking, got %q", bookResp.ResponseType)
	}
	idMatch := regexp.MustCompile(`bk_[0-9a-f]{8}`).FindString(bookResp.Text)
	if idMatch == "" {
		t.Fatalf("expected booking ID in response: %q", bookResp.Text)
	}

	// 4. Record outcome -> in_channel
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, signedSlackReq(t, "secret123", now, baseForm("outcome "+idMatch+" pass great systems design")))
	var outResp slack.Response
	_ = json.NewDecoder(rec.Body).Decode(&outResp)
	if outResp.ResponseType != slack.ResponseTypeInChannel || !strings.Contains(outResp.Text, "*pass*") {
		t.Fatalf("unexpected outcome response: %+v", outResp)
	}

	// 5. List -> ephemeral
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, signedSlackReq(t, "secret123", now, baseForm("list --user <@U01|alice>")))
	var listResp slack.Response
	_ = json.NewDecoder(rec.Body).Decode(&listResp)
	if listResp.ResponseType != slack.ResponseTypeEphemeral || !strings.Contains(listResp.Text, idMatch) {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	// 6. List --csv -> ephemeral + private DM upload
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, signedSlackReq(t, "secret123", now, baseForm("list --csv")))
	var csvResp slack.Response
	_ = json.NewDecoder(rec.Body).Decode(&csvResp)
	if csvResp.ResponseType != slack.ResponseTypeEphemeral {
		t.Fatalf("expected ephemeral for csv, got %q", csvResp.ResponseType)
	}
	if up.lastUserID != "U_BOOKER" || !strings.Contains(string(up.lastData), idMatch) {
		t.Fatalf("expected CSV uploaded to U_BOOKER with %s, got user=%q data=%q", idMatch, up.lastUserID, string(up.lastData))
	}

	// 7. Stats -> ephemeral with 100.0% pass rate
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, signedSlackReq(t, "secret123", now, baseForm("stats")))
	var statsResp slack.Response
	_ = json.NewDecoder(rec.Body).Decode(&statsResp)
	if statsResp.ResponseType != slack.ResponseTypeEphemeral || !strings.Contains(statsResp.Text, "100.0%") {
		t.Fatalf("unexpected stats response: %+v", statsResp)
	}

	// 8. Remove -> in_channel
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, signedSlackReq(t, "secret123", now, baseForm("remove "+idMatch)))
	var rmResp slack.Response
	_ = json.NewDecoder(rec.Body).Decode(&rmResp)
	if rmResp.ResponseType != slack.ResponseTypeInChannel || !strings.Contains(rmResp.Text, "Removed interview") {
		t.Fatalf("unexpected remove response: %+v", rmResp)
	}
}

func TestRESTAPIAuthAndCSV(t *testing.T) {
	st := store.NewMemoryStore()
	srv := NewServer(st, nil, Config{
		APIToken: "super-secret-token",
	})

	// Missing auth -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/v1/interviews", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Create via REST API
	body := `{"candidate_initials":"JD","scheduled_at":"2026-12-20T14:00","interviewers":[{"user_id":"U1","username":"alice"}],"created_by_user_id":"U9","created_by_username":"mike","source_channel_id":"C1","source_channel_name":"eng"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/interviews", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer super-secret-token")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// Export CSV with audit columns
	req = httptest.NewRequest(http.MethodGet, "/api/v1/interviews?format=csv&audit=true", nil)
	req.Header.Set("Authorization", "Bearer super-secret-token")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "created_by_username") || !strings.Contains(rec.Body.String(), "eng") {
		t.Fatalf("expected audit columns in CSV, got: %s", rec.Body.String())
	}
}
