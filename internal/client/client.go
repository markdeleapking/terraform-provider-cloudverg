// Package client talks to the VergShield part of the Cloudverg console API.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultURL is the address of the hosted API.
const DefaultURL = "https://api.cloudverg.com"

const (
	maxAttempts  = 5
	maxRetryWait = 65 * time.Second
	maxBody      = 8 << 20
)

var keyShape = regexp.MustCompile(`^vgk_[A-Za-z0-9_-]{20,80}$`)

// Client is safe for concurrent use.
type Client struct {
	base      string
	key       string
	userAgent string
	http      *http.Client
	// sleep is replaced in tests.
	sleep func(context.Context, time.Duration) error
}

// New checks the address and the key and returns a client.
func New(baseURL, key, version string) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("%q is not a web address such as %s", baseURL, DefaultURL)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the API address must not hold a user name, a query or a fragment")
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		return nil, fmt.Errorf("the API address %s uses http, which would send the API key unencrypted: use https", u.Redacted())
	}
	key = strings.TrimSpace(key)
	if !keyShape.MatchString(key) {
		return nil, errors.New("the API key does not look like a workspace key: it starts with vgk_ and is made under Settings, API keys")
	}
	return &Client{
		base:      strings.TrimRight(u.String(), "/"),
		key:       key,
		userAgent: "terraform-provider-cloudverg/" + version,
		http:      &http.Client{Timeout: 60 * time.Second},
		sleep:     sleep,
	}, nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Error is an error answer from the API.
type Error struct {
	Status  int
	Code    string
	Message string
	Body    []byte
}

func (e *Error) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("the API answered %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("%s (%d %s)", e.Message, e.Status, e.Code)
}

// IsNotFound tells whether the API said the thing does not exist.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound && e.Code == "not_found"
}

func parseError(status int, body []byte) *Error {
	out := &Error{Status: status, Body: body}
	var wrapped struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &wrapped) == nil && len(wrapped.Error) > 0 {
		var obj struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(wrapped.Error, &obj) == nil {
			out.Code, out.Message = obj.Code, obj.Message
		}
	}
	if out.Message == "" {
		out.Message = http.StatusText(status)
	}
	return out
}

func newKey() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "tf-" + hex.EncodeToString(b), nil
}

// do sends one request. Every write carries an Idempotency-Key, so a retry never does the work twice.
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var payload []byte
	if in != nil {
		var err error
		if payload, err = json.Marshal(in); err != nil {
			return err
		}
	}
	idem := ""
	if method != http.MethodGet {
		var err error
		if idem, err = newKey(); err != nil {
			return err
		}
	}
	for attempt := 1; ; attempt++ {
		status, header, body, err := c.send(ctx, method, path, payload, idem)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt < maxAttempts && (err != nil || retryable(status, body)) {
			if serr := c.sleep(ctx, wait(attempt, header)); serr != nil {
				return serr
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("could not reach the Cloudverg API: %w", err)
		}
		if status < 200 || status > 299 {
			return parseError(status, body)
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("the API sent an answer that is not the expected JSON: %w", err)
		}
		return nil
	}
}

func (c *Client) send(ctx context.Context, method, path string, payload []byte, idem string) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return 0, nil, nil, err
	}
	return res.StatusCode, res.Header, body, nil
}

func retryable(status int, body []byte) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	case http.StatusConflict:
		return parseError(status, body).Code == "idempotency_in_progress"
	}
	return false
}

func wait(attempt int, h http.Header) time.Duration {
	if h != nil {
		if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s >= 0 {
			return min(time.Duration(s)*time.Second, maxRetryWait)
		}
	}
	return time.Duration(1<<(attempt-1)) * time.Second
}
