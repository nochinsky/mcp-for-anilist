// Package anilist is the AniList side: a GraphQL client that respects AniList's rate limit,
// and the MCP tools built on it.
package anilist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Endpoint is AniList's GraphQL API.
const Endpoint = "https://graphql.anilist.co"

// Client sends GraphQL requests to AniList, one at a time: the rate limit (30 to 90 requests a
// minute, AniList varies it) is per account, so concurrent requests would only queue there.
type Client struct {
	URL       string
	Token     func() (string, error) // read for every request, so a replaced token works at once
	UserAgent string
	HTTP      *http.Client

	sleep func(ctx context.Context, d time.Duration) error
	now   func() time.Time
	turn  chan struct{} // holds one value while a request is in flight
	until time.Time     // no request before this: the rate limit's window is used up
}

// NewClient makes a client for AniList's API.
func NewClient(token func() (string, error), userAgent string) *Client {
	return &Client{
		URL: Endpoint, Token: token, UserAgent: userAgent,
		HTTP: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // never send the token anywhere else
		}},
		sleep: sleep, now: time.Now, turn: make(chan struct{}, 1),
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

const (
	requestTimeout = 30 * time.Second
	// maxWait is the longest wait for the rate limit: longer is an error, so that a tool call
	// ends well inside the minute MCP clients commonly allow it.
	maxWait = 40 * time.Second
)

// Do runs a query or mutation and decodes its data into out.
func (c *Client) Do(ctx context.Context, query string, vars map[string]any, out any) error {
	select {
	case c.turn <- struct{}{}:
		defer func() { <-c.turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	token, err := c.Token()
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	write := strings.HasPrefix(strings.TrimSpace(query), "mutation")
	for retried := false; ; retried = true {
		if wait := c.until.Sub(c.now()); wait > maxWait {
			return fmt.Errorf("AniList's rate limit is reached: try again in %s", wait.Round(time.Second))
		} else if wait > 0 {
			if err := c.sleep(ctx, wait); err != nil {
				return err
			}
		}
		status, header, data, err := c.post(ctx, token, body)
		c.limit(status, header)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if write {
				return fmt.Errorf("lost the connection to AniList while saving, so the change may or may not "+
					"have been made: read the entry before trying again (%v)", err)
			}
			return fmt.Errorf("cannot reach AniList: %v", err)
		}
		if status == http.StatusTooManyRequests {
			// A refused request was not carried out, so trying again is safe, writes included.
			if !retried {
				continue
			}
			return fmt.Errorf("AniList's rate limit is reached: try again in %s", c.until.Sub(c.now()).Round(time.Second))
		}
		return decode(status, data, write, out)
	}
}

func (c *Client) post(ctx context.Context, token string, body []byte) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	return resp.StatusCode, resp.Header, data, err
}

// limit remembers when the next request may go, from AniList's rate limit headers.
func (c *Client) limit(status int, h http.Header) {
	if h == nil || (status != http.StatusTooManyRequests && h.Get("X-RateLimit-Remaining") != "0") {
		return
	}
	until := c.now().Add(time.Minute) // the window AniList counts in
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil {
		until = c.now().Add(time.Duration(s) * time.Second)
	} else if s, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		until = time.Unix(s, 0)
	}
	c.until = until
}

// ErrToken means AniList refused the token.
var ErrToken = errors.New("AniList refused the access token (expired or revoked): " +
	"make a new one and save it (mcp-for-anilist help)")

func decode(status int, data []byte, write bool, out any) error {
	var envelope struct {
		Data   json.RawMessage
		Errors []struct {
			Message    string
			Status     int
			Validation json.RawMessage // {"field": ["what is wrong"]} when Message is "validation"
		}
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		if status >= 500 && write {
			return fmt.Errorf("AniList had a problem while saving (HTTP %d), so the change may or may not have "+
				"been made: read the entry before trying again", status)
		}
		if status >= 500 {
			return fmt.Errorf("AniList is having problems (HTTP %d): try again later", status)
		}
		return fmt.Errorf("AniList answered HTTP %d without JSON", status)
	}
	if status == http.StatusUnauthorized || (len(envelope.Errors) > 0 && envelope.Errors[0].Status == http.StatusUnauthorized) {
		return ErrToken
	}
	if len(envelope.Errors) > 0 {
		e := envelope.Errors[0]
		if e.Message == "Invalid token" {
			return ErrToken
		}
		return &Error{Status: e.Status, Message: e.Message, Details: problems(e.Validation)}
	}
	if status != http.StatusOK || len(envelope.Data) == 0 {
		return fmt.Errorf("AniList answered HTTP %d", status)
	}
	return json.Unmarshal(envelope.Data, out)
}

// problems flattens AniList's validation details into "field: problem" lines.
func problems(raw json.RawMessage) []string {
	var fields map[string][]string
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	var out []string
	for field, msgs := range fields {
		for _, m := range msgs {
			out = append(out, field+": "+m)
		}
	}
	slices.Sort(out)
	return out
}

// Error is an error AniList reported, such as "Not Found." for an unknown media ID.
type Error struct {
	Status  int
	Message string
	Details []string // what failed validation
}

func (e *Error) Error() string {
	msg := "AniList: " + strings.TrimSuffix(e.Message, ".")
	if len(e.Details) > 0 {
		msg += " (" + strings.Join(e.Details, "; ") + ")"
	}
	return msg
}

// NotFound tells whether AniList said the thing asked for doesn't exist.
func NotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}
