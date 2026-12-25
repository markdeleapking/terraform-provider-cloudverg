package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "vgk_test_0123456789abcdefghij"

// fakeAPI answers like the console API, for one network called "lab".
type fakeAPI struct {
	*httptest.Server
	mu        sync.Mutex
	version   int64
	text      string
	mode      string
	approvals bool
	waiting   map[string]any
	grants    []map[string]any
	publishes int
	nextID    int
	vault     fakeVault
	apps      fakeApps
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{mode: "watch"}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeAPI) with(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	reply(w, status, map[string]any{"error": map[string]any{"code": code, "message": message}})
}

func (f *fakeAPI) check(text, mode string) (bool, map[string]any) {
	errs, failures := []any{}, []any{}
	for i, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "bad") {
			errs = append(errs, map[string]any{"line": i + 1, "message": "This line is not a rule."})
		}
		if strings.HasPrefix(l, "test fails") {
			failures = append(failures, map[string]any{"line": i + 1, "message": "Expected allow, got deny."})
		}
	}
	var drop any
	if mode == "enforce" && f.mode != "enforce" && strings.Contains(text, "tag:narrow") {
		drop = map[string]any{"total": 1, "connections": []any{map[string]any{"from": "web-1", "to": "db-1", "protocol": "tcp", "port": 6379}}, "suggested_rules": []any{"allow node:web-1 -> node:db-1 tcp/6379"}}
	}
	ok := len(errs)+len(failures) == 0
	return ok, map[string]any{"ok": ok, "errors": errs, "warnings": []any{}, "tests": map[string]any{"total": len(failures), "failed": len(failures), "failures": failures}, "would_drop": drop}
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+testKey {
		fail(w, 401, "unauthorized", "The key is not right.")
		return
	}
	if r.Method != http.MethodGet && r.Header.Get("Idempotency-Key") == "" {
		fail(w, 400, "bad_request", "No Idempotency-Key.")
		return
	}
	if f.vault.serve(w, r) || f.apps.serve(w, r) {
		return
	}
	var in struct {
		Text, Mode, Note, From, To, Ports, Reason, Duration, Until string
		Publish                                                    bool
		ConfirmDrops                                               bool `json:"confirm_drops"`
	}
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	p := r.URL.Path
	switch {
	case p == "/v1/mesh/networks/lab":
		reply(w, 200, map[string]any{"id": "net_1", "name": "Lab", "slug": "lab", "address_range": "192.0.2.0/24", "topology": "full", "port": 51820, "mtu": nil, "approval_required": false, "key_expiry_days": nil, "created_at": "2026-12-01T00:00:00Z"})
	case !strings.HasPrefix(p, "/v1/shield/networks/lab/"):
		fail(w, 404, "not_found", "No network with that name.")
	case strings.HasSuffix(p, "/policy/check"):
		ok, body := f.check(in.Text, in.Mode)
		status := 200
		if !ok {
			status = 422
		}
		reply(w, status, body)
	case strings.HasSuffix(p, "/policy") && r.Method == http.MethodGet:
		var at any
		if f.version > 0 {
			at = fmt.Sprintf("2026-12-01T00:00:%02dZ", f.version%60)
		}
		reply(w, 200, map[string]any{"mode": f.mode, "version": f.version, "published": f.text, "published_at": at})
	case strings.HasSuffix(p, "/policy"):
		ok, body := f.check(in.Text, in.Mode)
		if !ok {
			fail(w, 422, "invalid_policy", "The policy has errors.")
			return
		}
		if body["would_drop"] != nil && !in.ConfirmDrops {
			fail(w, 409, "would_drop", "1 connection would be dropped.")
			return
		}
		f.publishes++
		if f.approvals {
			f.nextID++
			f.waiting = map[string]any{"text": in.Text, "mode": in.Mode}
			reply(w, 200, map[string]any{"state": "pending", "id": fmt.Sprintf("ap_%d", f.nextID)})
			return
		}
		f.version, f.text, f.mode = f.version+1, in.Text, in.Mode
		reply(w, 200, map[string]any{"state": "published", "version": f.version})
	case strings.HasSuffix(p, "/grants") && r.Method == http.MethodGet:
		reply(w, 200, map[string]any{"grants": f.grants})
	case strings.HasSuffix(p, "/grants"):
		if f.version == 0 {
			fail(w, 409, "no_policy", "Publish a policy first.")
			return
		}
		f.nextID++
		secs := map[string]int{"1h": 3600, "8h": 28800, "1d": 86400, "7d": 604800}[in.Duration]
		now := time.Now().UTC()
		ends := now.Add(time.Duration(secs) * time.Second)
		if in.Until != "" {
			day, _ := time.Parse("2006-01-02", in.Until)
			ends = day.Add(24*time.Hour - time.Second)
			secs = int(ends.Sub(now).Seconds())
		}
		g := map[string]any{"id": fmt.Sprintf("gr_%d", f.nextID), "from": in.From, "to": in.To, "ports": in.Ports, "reason": in.Reason, "state": "active", "duration_sec": secs, "created_at": now.Format(time.RFC3339), "starts_at": now.Format(time.RFC3339), "expires_at": ends.Format(time.RFC3339)}
		f.grants = append([]map[string]any{g}, f.grants...)
		reply(w, 201, g)
	case r.Method == http.MethodDelete:
		for _, g := range f.grants {
			if strings.HasSuffix(p, "/"+g["id"].(string)) && g["state"] == "active" {
				g["state"] = "revoked"
				reply(w, 200, map[string]any{"revoked": g["id"]})
				return
			}
		}
		fail(w, 404, "not_found", "That grant is not active.")
	default:
		fail(w, 404, "not_found", "No such page.")
	}
}

// approve publishes the change that waits.
func (f *fakeAPI) approve() {
	f.with(func() {
		f.version, f.text, f.mode, f.waiting = f.version+1, f.waiting["text"].(string), f.waiting["mode"].(string), nil
	})
}
