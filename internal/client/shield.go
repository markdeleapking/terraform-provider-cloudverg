package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

// Network is a VergMesh network.
type Network struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Slug             string `json:"slug"`
	AddressRange     string `json:"address_range"`
	Topology         string `json:"topology"`
	Port             *int64 `json:"port"`
	MTU              *int64 `json:"mtu"`
	ApprovalRequired bool   `json:"approval_required"`
	KeyExpiryDays    *int64 `json:"key_expiry_days"`
	CreatedAt        string `json:"created_at"`
}

// Policy is the policy of a network as it is now. Version 0 means nothing is published.
type Policy struct {
	Mode        string `json:"mode"`
	Version     int64  `json:"version"`
	Published   string `json:"published"`
	PublishedAt string `json:"published_at"`
}

// PublishInput is what a publish sends.
type PublishInput struct {
	Text         string `json:"text"`
	Publish      bool   `json:"publish"`
	Mode         string `json:"mode"`
	Note         string `json:"note,omitempty"`
	ConfirmDrops bool   `json:"confirm_drops,omitempty"`
}

// PublishResult is "published" with a version, or "pending" with the id of the change that waits for a second person.
type PublishResult struct {
	State   string `json:"state"`
	Version int64  `json:"version"`
	ID      string `json:"id"`
}

// Issue is an error or a warning about one line.
type Issue struct {
	Line    int64  `json:"line"`
	Message string `json:"message"`
}

// Connection is live traffic that a policy would stop.
type Connection struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Protocol string `json:"protocol"`
	Port     int64  `json:"port"`
	Reason   string `json:"reason"`
}

// Drops lists the live traffic a policy would stop.
type Drops struct {
	Total          int64        `json:"total"`
	Connections    []Connection `json:"connections"`
	SuggestedRules []string     `json:"suggested_rules"`
}

// Check is the answer to a policy check. Nothing is saved by it.
type Check struct {
	OK       *bool   `json:"ok"`
	Errors   []Issue `json:"errors"`
	Warnings []Issue `json:"warnings"`
	Tests    struct {
		Total    int64   `json:"total"`
		Failed   int64   `json:"failed"`
		Failures []Issue `json:"failures"`
	} `json:"tests"`
	WouldDrop *Drops `json:"would_drop"`
}

// Grant is temporary access.
type Grant struct {
	ID          string  `json:"id"`
	From        string  `json:"from"`
	To          string  `json:"to"`
	Ports       string  `json:"ports"`
	Reason      string  `json:"reason"`
	State       string  `json:"state"`
	DurationSec int64   `json:"duration_sec"`
	CreatedAt   string  `json:"created_at"`
	StartsAt    *string `json:"starts_at"`
	ExpiresAt   *string `json:"expires_at"`
}

// GrantInput asks for temporary access. Exactly one of Duration and Until is set.
type GrantInput struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Ports    string `json:"ports"`
	Reason   string `json:"reason"`
	Duration string `json:"duration,omitempty"`
	Until    string `json:"until,omitempty"`
}

func shield(network, rest string) string {
	return "/v1/shield/networks/" + url.PathEscape(network) + rest
}

// GetNetwork reads one network by its short name.
func (c *Client) GetNetwork(ctx context.Context, name string) (*Network, error) {
	out := &Network{}
	return out, c.do(ctx, http.MethodGet, "/v1/mesh/networks/"+url.PathEscape(name), nil, out)
}

// GetPolicy reads the policy of a network.
func (c *Client) GetPolicy(ctx context.Context, network string) (*Policy, error) {
	out := &Policy{}
	return out, c.do(ctx, http.MethodGet, shield(network, "/policy"), nil, out)
}

// PublishPolicy publishes a policy.
func (c *Client) PublishPolicy(ctx context.Context, network string, in PublishInput) (*PublishResult, error) {
	in.Publish = true
	out := &PublishResult{}
	return out, c.do(ctx, http.MethodPost, shield(network, "/policy"), in, out)
}

// CheckPolicy checks a policy against the network as it is now, without saving it.
func (c *Client) CheckPolicy(ctx context.Context, network, text, mode string) (*Check, error) {
	out := &Check{}
	err := c.do(ctx, http.MethodPost, shield(network, "/policy/check"), map[string]string{"text": text, "mode": mode}, out)
	// A policy that fails the check comes back as 422 with the same answer in it.
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusUnprocessableEntity && e.Code == "" {
		failed := &Check{}
		if json.Unmarshal(e.Body, failed) == nil && failed.OK != nil {
			return failed, nil
		}
	}
	if err == nil && out.OK == nil {
		return nil, errors.New("the policy check sent an answer with no result in it")
	}
	return out, err
}

// ListGrants returns the newest 100 grants of a network.
func (c *Client) ListGrants(ctx context.Context, network string) ([]Grant, error) {
	var out struct {
		Grants []Grant `json:"grants"`
	}
	err := c.do(ctx, http.MethodGet, shield(network, "/grants"), nil, &out)
	return out.Grants, err
}

// CreateGrant gives temporary access.
func (c *Client) CreateGrant(ctx context.Context, network string, in GrantInput) (*Grant, error) {
	out := &Grant{}
	return out, c.do(ctx, http.MethodPost, shield(network, "/grants"), in, out)
}

// RevokeGrant ends temporary access. A grant that has already ended is reported as not found.
func (c *Client) RevokeGrant(ctx context.Context, network, id string) error {
	return c.do(ctx, http.MethodDelete, shield(network, "/grants/"+url.PathEscape(id)), nil, nil)
}
