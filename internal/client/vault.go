package client

import (
	"context"
	"net/http"
	"net/url"
)

// VaultMachine is a machine that holds a vault.
type VaultMachine struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// VaultRepository is a git repository kept in a vault.
type VaultRepository struct {
	Name string `json:"name"`
}

// Vault is a VergVault vault: git repositories on one primary machine, copied to others.
type Vault struct {
	ID                    string            `json:"id"`
	Name                  string            `json:"name"`
	Slug                  string            `json:"slug"`
	Network               string            `json:"network"`
	Mode                  string            `json:"mode"`
	EveryMin              int64             `json:"every_min"`
	Port                  int64             `json:"port"`
	SnapshotYears         int64             `json:"snapshot_years"`
	RestoreCheckEveryDays int64             `json:"restore_check_every_days"`
	CreatedAt             string            `json:"created_at"`
	Machines              []VaultMachine    `json:"machines"`
	Repositories          []VaultRepository `json:"repositories"`
}

// VaultInput makes a vault. A setting that is nil gets the console's default.
type VaultInput struct {
	Name                  string   `json:"name"`
	Network               string   `json:"network"`
	Primary               string   `json:"primary"`
	Replicas              []string `json:"replicas"`
	Repositories          []string `json:"repositories"`
	Mode                  *string  `json:"mode,omitempty"`
	EveryMin              *int64   `json:"every_min,omitempty"`
	RestoreCheckEveryDays *int64   `json:"restore_check_every_days,omitempty"`
}

// VaultChange changes settings of a vault. What is nil stays as it is. Primary promotes a machine that holds a copy.
type VaultChange struct {
	Name                  *string `json:"name,omitempty"`
	Mode                  *string `json:"mode,omitempty"`
	EveryMin              *int64  `json:"every_min,omitempty"`
	RestoreCheckEveryDays *int64  `json:"restore_check_every_days,omitempty"`
	SnapshotYears         *int64  `json:"snapshot_years,omitempty"`
	Primary               *string `json:"primary,omitempty"`
}

func vault(id, rest string) string { return "/v1/vault/vaults/" + url.PathEscape(id) + rest }

// GetVault reads a vault by its id or short name.
func (c *Client) GetVault(ctx context.Context, id string) (*Vault, error) {
	out := &Vault{}
	return out, c.do(ctx, http.MethodGet, vault(id, ""), nil, out)
}

// CreateVault makes a vault.
func (c *Client) CreateVault(ctx context.Context, in VaultInput) (*Vault, error) {
	out := &Vault{}
	return out, c.do(ctx, http.MethodPost, "/v1/vault/vaults", in, out)
}

// ChangeVault changes settings, or the primary.
func (c *Client) ChangeVault(ctx context.Context, id string, in VaultChange) error {
	return c.do(ctx, http.MethodPatch, vault(id, ""), in, nil)
}

// DeleteVault stops managing a vault. The repositories stay on every machine.
func (c *Client) DeleteVault(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, vault(id, ""), nil, nil)
}

// AddVaultMachine makes a machine keep a copy.
func (c *Client) AddVaultMachine(ctx context.Context, id, machine string) error {
	return c.do(ctx, http.MethodPost, vault(id, "/members"), map[string]string{"node": machine}, nil)
}

// RemoveVaultMachine stops a machine keeping a copy. Its folders stay.
func (c *Client) RemoveVaultMachine(ctx context.Context, id, machine string) error {
	return c.do(ctx, http.MethodDelete, vault(id, "/members/"+url.PathEscape(machine)), nil, nil)
}

// AddVaultRepositories adds repositories to a vault.
func (c *Client) AddVaultRepositories(ctx context.Context, id string, names []string) error {
	return c.do(ctx, http.MethodPost, vault(id, "/repos"), map[string][]string{"names": names}, nil)
}

// RemoveVaultRepository stops copying a repository. Its folders stay.
func (c *Client) RemoveVaultRepository(ctx context.Context, id, name string) error {
	return c.do(ctx, http.MethodDelete, vault(id, "/repos/"+url.PathEscape(name)), nil, nil)
}
