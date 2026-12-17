package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// FileUploader uploads CSV exports privately to a Slack user's DM.
type FileUploader interface {
	UploadPrivateCSV(ctx context.Context, userID, filename, title string, data []byte) error
}

// WebClient talks to the Slack Web API using a Bot Token (requires files:write and im:write).
type WebClient struct {
	BotToken   string
	BaseURL    string
	HTTPClient *http.Client
}

// NewWebClient creates a Slack WebClient targeting https://slack.com/api.
func NewWebClient(botToken string) *WebClient {
	return &WebClient{
		BotToken: botToken,
		BaseURL:  "https://slack.com/api",
		HTTPClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

func (c *WebClient) apiURL(method string) string {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = "https://slack.com/api"
	}
	return base + "/" + method
}

func (c *WebClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

// UploadPrivateCSV opens a DM with userID and uploads data as a CSV file using Slack's v2 upload flow.
func (c *WebClient) UploadPrivateCSV(ctx context.Context, userID, filename, title string, data []byte) error {
	if c.BotToken == "" {
		return errors.New("slack bot token is not configured")
	}

	dmChannelID, err := c.openDM(ctx, userID)
	if err != nil {
		return fmt.Errorf("open DM with %s: %w", userID, err)
	}

	uploadURL, fileID, err := c.getUploadURL(ctx, filename, len(data))
	if err != nil {
		return fmt.Errorf("get upload url: %w", err)
	}

	if err := c.uploadBytes(ctx, uploadURL, data); err != nil {
		return fmt.Errorf("upload csv bytes: %w", err)
	}

	if err := c.completeUpload(ctx, dmChannelID, fileID, title); err != nil {
		return fmt.Errorf("complete upload: %w", err)
	}

	return nil
}

func (c *WebClient) openDM(ctx context.Context, userID string) (string, error) {
	payload, _ := json.Marshal(map[string]string{"users": userID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL("conversations.open"), bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.BotToken)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var out struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Channel struct {
			ID string `json:"id"`
		} `json:"channel"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if !out.OK {
		return "", fmt.Errorf("slack conversations.open error: %s", out.Error)
	}
	if out.Channel.ID == "" {
		return "", errors.New("slack conversations.open returned empty channel id")
	}
	return out.Channel.ID, nil
}

func (c *WebClient) getUploadURL(ctx context.Context, filename string, length int) (string, string, error) {
	form := url.Values{}
	form.Set("filename", filename)
	form.Set("length", strconv.Itoa(length))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL("files.getUploadURLExternal"), strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.BotToken)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	var out struct {
		OK        bool   `json:"ok"`
		Error     string `json:"error"`
		UploadURL string `json:"upload_url"`
		FileID    string `json:"file_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", "", err
	}
	if !out.OK {
		return "", "", fmt.Errorf("slack files.getUploadURLExternal error: %s", out.Error)
	}
	return out.UploadURL, out.FileID, nil
}

func (c *WebClient) uploadBytes(ctx context.Context, uploadURL string, data []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/csv; charset=utf-8")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("upload endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *WebClient) completeUpload(ctx context.Context, channelID, fileID, title string) error {
	payload, _ := json.Marshal(map[string]any{
		"channel_id": channelID,
		"files": []map[string]string{
			{"id": fileID, "title": title},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL("files.completeUploadExternal"), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.BotToken)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return err
	}
	if !out.OK {
		return fmt.Errorf("slack files.completeUploadExternal error: %s", out.Error)
	}
	return nil
}
