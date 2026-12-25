package client

import (
	"context"
	"net/http"
	"net/url"
)

// Server is a VergCloud server of the workspace.
type Server struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Zone        string  `json:"zone"`
	Country     *string `json:"country"`
	Size        string  `json:"size"`
	MonthCents  int64   `json:"month_cents"`
	Address     *string `json:"address"`
	OS          *string `json:"os"`
	VCPU        *int64  `json:"vcpu"`
	RAMMB       *int64  `json:"ram_mb"`
	DiskGB      *int64  `json:"disk_gb"`
	PaidThrough *string `json:"paid_through"`
}

// ListServers reads every VergCloud server of the workspace.
func (c *Client) ListServers(ctx context.Context) ([]Server, error) {
	var out struct {
		Servers []Server `json:"servers"`
	}
	return out.Servers, c.do(ctx, http.MethodGet, "/v1/cloud/servers", nil, &out)
}

// App is an app VergShip runs on one of the workspace's machines.
type App struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	State     string  `json:"state"`
	Kind      string  `json:"kind"`
	SpecSHA   string  `json:"spec_sha"`
	DeployKey *string `json:"deploy_key"`
	Node      struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"node"`
	Live *struct {
		Release string  `json:"release"`
		Commit  *string `json:"commit"`
	} `json:"live"`
}

// GetApp reads one app by the machine it is on and its name.
func (c *Client) GetApp(ctx context.Context, node, name string) (*App, error) {
	out := &App{}
	return out, c.do(ctx, http.MethodGet, "/v1/ship/apps/"+url.PathEscape(node)+"/"+url.PathEscape(name), nil, out)
}

// Monitor is a VergMind monitor. Every field the API has is kept, so a change of one leaves the others alone.
type Monitor map[string]any

// Text reads a field as text, or "" when it is not there.
func (m Monitor) Text(field string) string { s, _ := m[field].(string); return s }

// ListMonitors reads every monitor of the workspace.
func (c *Client) ListMonitors(ctx context.Context) ([]Monitor, error) {
	var out struct {
		Monitors []Monitor `json:"monitors"`
	}
	return out.Monitors, c.do(ctx, http.MethodGet, "/v1/mind/monitors", nil, &out)
}

// MonitorEntry reads the settings of the monitor with this name, or nil when there is none.
func (c *Client) MonitorEntry(ctx context.Context, name string) (Monitor, error) {
	var file struct {
		Monitors []Monitor `json:"monitors"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/mind/monitors/file", nil, &file); err != nil {
		return nil, err
	}
	for _, m := range file.Monitors {
		if m.Text("name") == name {
			return m, nil
		}
	}
	return nil, nil
}

// PutMonitor makes the monitor with the name of this entry match it, and adds it when there is none.
func (c *Client) PutMonitor(ctx context.Context, entry Monitor) error {
	return c.do(ctx, http.MethodPut, "/v1/mind/monitors/file", map[string]any{"monitors": []Monitor{entry}}, nil)
}

// DeleteMonitor removes a monitor and its history.
func (c *Client) DeleteMonitor(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/mind/monitors/"+url.PathEscape(id), nil, nil)
}

// Env is the environment the verg command needs to work with the same workspace.
func (c *Client) Env() []string { return []string{"VERG_API=" + c.base, "VERG_API_KEY=" + c.key} }
