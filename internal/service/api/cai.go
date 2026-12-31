package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Hararest advertises 1.5 s for running c.ai jobs; this is only the fallback.
const caiPollInterval = 1500 * time.Millisecond

type CAICharacter struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Title        string `json:"title"`
	Author       string `json:"author"`
	Interactions int64  `json:"interactions"`
}

type CAIChat struct {
	ChatID        string `json:"chatId"`
	CharacterName string `json:"characterName"`
	Greeting      string `json:"greeting"`
}

// CAIFailure is an expected c.ai failure reported by Hararest. Message is
// fixed, user-facing text; Code drives retries such as chat_not_found.
type CAIFailure struct {
	Code    string
	Message string
}

func (e *CAIFailure) Error() string {
	if e.Message == "" {
		return "c.ai gagal memproses permintaan."
	}
	return e.Message
}

// ServerFault is false when c.ai refused what the user wrote or asked for.
func (e *CAIFailure) ServerFault() bool { return e.Code != "filtered" && e.Code != "chat_not_found" }

type caiOutcome[T any] struct {
	OK      bool   `json:"ok"`
	Value   T      `json:"value"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (c *Client) CAISearch(ctx context.Context, query string, limit int) ([]CAICharacter, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return nil, err
	}
	u.Path = "/api/cai/characters"
	q := u.Query()
	q.Set("q", query)
	q.Set("limit", strconv.Itoa(limit))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readAPIError("c.ai", resp)
	}
	var result APIResponse[struct {
		Characters []CAICharacter `json:"characters"`
	}]
	if err := decodeAPIResponse(resp, &result); err != nil {
		return nil, err
	}
	return result.Data.Characters, nil
}

func (c *Client) CAIStartChat(ctx context.Context, key, characterID string) (*CAIChat, error) {
	job, err := c.runJob(ctx, "/api/cai/chats", key, map[string]string{"characterId": characterID}, caiPollInterval)
	if err != nil {
		return nil, err
	}
	chat, err := decodeCAIOutcome[CAIChat](job)
	if err != nil {
		return nil, err
	}
	if chat.ChatID == "" || chat.CharacterName == "" {
		return nil, fmt.Errorf("Hasil job c.ai tidak valid")
	}
	return &chat, nil
}

func (c *Client) CAISend(ctx context.Context, key, chatID, characterID, text string) (string, error) {
	endpoint := "/api/cai/chats/" + url.PathEscape(chatID) + "/messages"
	job, err := c.runJob(ctx, endpoint, key, map[string]string{"characterId": characterID, "text": text}, caiPollInterval)
	if err != nil {
		return "", err
	}
	reply, err := decodeCAIOutcome[struct {
		Reply string `json:"reply"`
	}](job)
	if err != nil {
		return "", err
	}
	if reply.Reply == "" {
		return "", fmt.Errorf("Hasil job c.ai tidak valid")
	}
	return reply.Reply, nil
}

func decodeCAIOutcome[T any](job *mediaJob) (T, error) {
	var outcome caiOutcome[T]
	if job.Result.Kind != "data" || json.Unmarshal(job.Result.Data, &outcome) != nil {
		return outcome.Value, fmt.Errorf("Hasil job c.ai tidak valid")
	}
	if !outcome.OK {
		return outcome.Value, &CAIFailure{Code: outcome.Code, Message: outcome.Message}
	}
	return outcome.Value, nil
}
