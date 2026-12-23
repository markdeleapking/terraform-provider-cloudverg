package provider

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// fakeVault answers like the console API for at most one vault. The first machine is the primary.
type fakeVault struct {
	on       bool
	name     string
	mode     string
	every    int64
	days     int64
	years    int64
	machines []string
	repos    []string
	writes   []string
	made     int
}

type vaultRequest struct {
	Name         *string  `json:"name"`
	Mode         *string  `json:"mode"`
	Primary      *string  `json:"primary"`
	Node         *string  `json:"node"`
	Every        *int64   `json:"every_min"`
	Days         *int64   `json:"restore_check_every_days"`
	Years        *int64   `json:"snapshot_years"`
	Replicas     []string `json:"replicas"`
	Repositories []string `json:"repositories"`
	Names        []string `json:"names"`
}

func (v *fakeVault) body() map[string]any {
	ms, rs := []any{}, []any{}
	for i, m := range v.machines {
		role := "replica"
		if i == 0 {
			role = "primary"
		}
		ms = append(ms, map[string]any{"name": m, "role": role})
	}
	for _, r := range v.repos {
		rs = append(rs, map[string]any{"name": r, "copies": []any{}})
	}
	return map[string]any{"id": "vlt_1", "name": v.name, "slug": "code", "network": "lab", "mode": v.mode, "every_min": v.every, "port": 9418,
		"snapshot_years": v.years, "restore_check_every_days": v.days, "created_at": "2026-12-01T00:00:00Z", "machines": ms, "repositories": rs}
}

func (v *fakeVault) apply(in vaultRequest) {
	if in.Mode != nil {
		v.mode = *in.Mode
	}
	if in.Every != nil {
		v.every = *in.Every
	}
	if in.Days != nil {
		v.days = *in.Days
	}
	if in.Years != nil {
		v.years = *in.Years
	}
}

// serve answers a vault request, and says false when the request is for something else.
func (v *fakeVault) serve(w http.ResponseWriter, r *http.Request) bool {
	p, ok := strings.CutPrefix(r.URL.Path, "/v1/vault/vaults")
	if !ok {
		return false
	}
	var in vaultRequest
	_ = json.NewDecoder(r.Body).Decode(&in)
	if r.Method != http.MethodGet {
		v.writes = append(v.writes, r.Method+" "+p)
	}
	if r.Method == http.MethodPost && p == "" {
		*v = fakeVault{on: true, name: *in.Name, mode: "follow", every: 15, days: 30, years: 1, machines: append([]string{*in.Primary}, in.Replicas...), repos: in.Repositories, writes: v.writes, made: v.made + 1}
		in.Years = nil // the console takes this one only as a change
		v.apply(in)
		reply(w, 201, v.body())
		return true
	}
	rest, found := strings.CutPrefix(p, "/vlt_1")
	if !found {
		rest, found = strings.CutPrefix(p, "/code")
	}
	if !found || !v.on {
		fail(w, 404, "not_found", "That vault is not in this workspace.")
		return true
	}
	kind, name, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
	same := func(m string) bool { return m == name }
	switch {
	case rest == "" && r.Method == http.MethodPatch:
		if in.Primary != nil {
			i := slices.Index(v.machines, *in.Primary)
			if i < 0 {
				fail(w, 422, "invalid", "That machine does not hold this vault.")
				return true
			}
			v.machines[0], v.machines[i] = v.machines[i], v.machines[0]
		}
		if in.Name != nil {
			v.name = *in.Name
		}
		v.apply(in)
	case rest == "" && r.Method == http.MethodDelete:
		v.on = false
	case kind == "members" && r.Method == http.MethodPost:
		v.machines = append(v.machines, *in.Node)
	case kind == "members" && name == v.machines[0]:
		fail(w, 422, "invalid", name+" is the primary.")
		return true
	case kind == "members":
		v.machines = slices.DeleteFunc(v.machines, same)
	case kind == "repos" && r.Method == http.MethodPost:
		v.repos = append(v.repos, in.Names...)
	case kind == "repos":
		v.repos = slices.DeleteFunc(v.repos, same)
	}
	reply(w, 200, v.body())
	return true
}
