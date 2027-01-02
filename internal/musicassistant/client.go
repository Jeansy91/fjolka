// Package musicassistant connects Fjolka with a Music Assistant server, whose
// players can then be used like Chromecasts (see internal/cast).
package musicassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jeansy91/fjolka/internal/cast"
)

var (
	// ErrUnreachable means no Music Assistant answered.
	ErrUnreachable = cast.ErrHubUnreachable
	// ErrToken means the token was refused.
	ErrToken = cast.ErrHubToken
	// ErrRights means the token's user may not do this.
	ErrRights = errors.New("the Music Assistant user lacks the permission")
	// ErrUnknownCommand means a Music Assistant that is too old.
	ErrUnknownCommand = errors.New("music assistant doesn't know the command")
)

// APIError is any other error Music Assistant reports.
type APIError struct {
	Status, Code int
	Details      string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("music assistant: status %d, code %d: %s", e.Status, e.Code, e.Details)
}

// Error codes of Music Assistant.
const (
	codeInvalidCommand = 12
	codeRights         = 22
)

const (
	callTimeout = 10 * time.Second
	// Starting a queue and setting up a source take longer.
	slowTimeout = 45 * time.Second
	// Answers are limited by what they can hold.
	maxItemsResponse = 64 << 20
	maxListResponse  = 8 << 20
	maxResponse      = 1 << 20
	// maxDetail is how much of Music Assistant's own error text is kept.
	maxDetail = 300
)

func responseLimit(command string) int {
	switch command {
	case "player_queues/items":
		return maxItemsResponse
	case "players/all", "players/get", "config/providers":
		return maxListResponse
	}
	return maxResponse
}

// short cuts a text of Music Assistant to maxDetail characters.
func short(s string) string {
	n := 0
	for i := range s {
		if n == maxDetail {
			return s[:i] + "…"
		}
		n++
	}
	return s
}

// The token must not follow a redirect to another address.
var httpClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type client struct{ url, token string }

// call runs a command and decodes its result into out, unless that is nil.
func (c client) call(ctx context.Context, command string, args map[string]any, out any) error {
	return c.callWithin(ctx, callTimeout, command, args, out)
}

func (c client) callWithin(ctx context.Context, timeout time.Duration, command string, args map[string]any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err := json.Marshal(map[string]any{"message_id": "1", "command": command, "args": args})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/api", bytes.NewReader(body))
	if err != nil {
		return ErrUnreachable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = res.Body.Close() }()
	limit := responseLimit(command)
	data, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if len(data) > limit {
		return fmt.Errorf("%w: answer too large", ErrUnreachable)
	}
	if res.StatusCode == http.StatusOK {
		if out == nil {
			if !json.Valid(data) {
				return fmt.Errorf("%w: not a Music Assistant", ErrUnreachable)
			}
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%w: unexpected answer to %s", ErrUnreachable, command)
		}
		return nil
	}
	var e struct {
		Code    *int   `json:"error_code"`
		Details string `json:"details"`
	}
	known := json.Unmarshal(data, &e) == nil && e.Code != nil
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return ErrToken
	case res.StatusCode == http.StatusForbidden || (known && *e.Code == codeRights):
		return ErrRights
	case !known:
		return fmt.Errorf("%w: status %d", ErrUnreachable, res.StatusCode)
	case *e.Code == codeInvalidCommand && bytes.HasPrefix([]byte(e.Details), []byte("Invalid Command")):
		return ErrUnknownCommand
	}
	return &APIError{Status: res.StatusCode, Code: *e.Code, Details: short(e.Details)}
}
