package slack

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	// MaxRequestAge is the maximum allowed clock skew for Slack request timestamps (replay protection).
	MaxRequestAge = 5 * time.Minute

	ResponseTypeEphemeral = "ephemeral"
	ResponseTypeInChannel = "in_channel"
)

// SlashCommand holds the fields sent by Slack in an application/x-www-form-urlencoded slash command payload.
type SlashCommand struct {
	TeamID      string
	ChannelID   string
	ChannelName string
	UserID      string
	UserName    string
	Command     string
	Text        string
	ResponseURL string
}

// Response is the JSON response returned to Slack for a slash command.
type Response struct {
	ResponseType string `json:"response_type"`
	Text         string `json:"text"`
}

// Ephemeral builds a private response visible only to the invoking user.
func Ephemeral(text string) Response {
	return Response{ResponseType: ResponseTypeEphemeral, Text: text}
}

// InChannel builds a response visible to everyone in the channel.
func InChannel(text string) Response {
	return Response{ResponseType: ResponseTypeInChannel, Text: text}
}

// VerifyRequest validates Slack's X-Slack-Signature (HMAC-SHA256) and X-Slack-Request-Timestamp headers.
func VerifyRequest(signingSecret string, headers http.Header, body []byte, now time.Time) error {
	if signingSecret == "" {
		return errors.New("slack signing secret is not configured")
	}

	tsHeader := headers.Get("X-Slack-Request-Timestamp")
	sigHeader := headers.Get("X-Slack-Signature")
	if tsHeader == "" || sigHeader == "" {
		return errors.New("missing Slack signature headers")
	}

	tsInt, err := strconv.ParseInt(tsHeader, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid Slack timestamp: %w", err)
	}

	reqTime := time.Unix(tsInt, 0)
	if math.Abs(now.Sub(reqTime).Seconds()) > MaxRequestAge.Seconds() {
		return errors.New("Slack request timestamp is too old")
	}

	baseString := "v0:" + tsHeader + ":" + string(body)
	mac := hmac.New(sha256.New, []byte(signingSecret))
	mac.Write([]byte(baseString))
	expected := "v0=" + hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(expected), []byte(sigHeader)) {
		return errors.New("invalid Slack signature")
	}
	return nil
}

// ParseSlashCommand parses a form-encoded Slack slash command body.
func ParseSlashCommand(body []byte) (SlashCommand, error) {
	vals, err := url.ParseQuery(string(body))
	if err != nil {
		return SlashCommand{}, fmt.Errorf("parse form body: %w", err)
	}
	return SlashCommand{
		TeamID:      vals.Get("team_id"),
		ChannelID:   vals.Get("channel_id"),
		ChannelName: vals.Get("channel_name"),
		UserID:      vals.Get("user_id"),
		UserName:    vals.Get("user_name"),
		Command:     vals.Get("command"),
		Text:        vals.Get("text"),
		ResponseURL: vals.Get("response_url"),
	}, nil
}
