package provider

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// fakeVerg stands in for the verg command: it keeps the app in files, and the fake console reads those.
const fakeVerg = `#!/bin/sh
d=$FAKE_VERG_DIR
[ "$VERG_API_KEY" = "$FAKE_WANT_KEY" ] && [ -n "$VERG_API" ] || { echo "verg: wrong workspace" >&2; exit 1; }
echo "$*" | sed 's|/[^ ]*/verg.toml|FILE|' >> "$d/log"
case "$2" in
check) grep -q broken "$3" && { echo "verg: $3 is not a spec VergShip can use" >&2; exit 1; }
  echo "app=$(sed -n 's/^app = "\(.*\)"/\1/p' "$3")"; exit 0 ;;
create|spec) cp "$5" "$d/spec" ;;
deploy) [ -n "$7" ] && echo "$7" > "$d/live" || echo none > "$d/live"; rm -f "$d/stopped" ;;
stop) touch "$d/stopped" ;;
remove) [ -f "$d/live" ] && [ ! -f "$d/stopped" ] && { echo "verg: stop it first" >&2; exit 1; }; rm -f "$d/spec" "$d/live" "$d/stopped" ;;
esac
echo '{}'
`

type fakeApps struct {
	dir      string
	monitors []map[string]any
	puts     int
}

func (f *fakeApps) serve(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.URL.Path == "/v1/cloud/servers":
		reply(w, 200, map[string]any{"servers": []any{map[string]any{"id": "srv_1", "name": "web", "state": "running", "zone": "eu-de", "country": "DE", "size": "v4", "month_cents": 1500, "address": "192.0.2.7", "vcpu": 4}}})
	case strings.HasPrefix(r.URL.Path, "/v1/ship/apps/"):
		spec, err := os.ReadFile(filepath.Join(f.dir, "spec"))
		if err != nil || r.URL.Path != "/v1/ship/apps/web-1/shop" {
			fail(w, 404, "not_found", "No app.")
			return true
		}
		out := map[string]any{"id": "app_1", "name": "shop", "state": "running", "kind": "node", "spec_sha": fmt.Sprintf("%x", sha256.Sum256(spec)), "deploy_key": "ssh-ed25519 AAAA shop", "node": map[string]any{"id": "nod_1", "name": "web-1"}}
		if live, err := os.ReadFile(filepath.Join(f.dir, "live")); err == nil {
			commit := strings.TrimSpace(string(live))
			out["live"] = map[string]any{"release": "r-" + commit[:4], "commit": commit}
		}
		if _, err := os.Stat(filepath.Join(f.dir, "stopped")); err == nil {
			out["state"] = "stopped"
		}
		reply(w, 200, out)
	case r.URL.Path == "/v1/mind/monitors":
		list := []any{}
		for _, m := range f.monitors {
			list = append(list, map[string]any{"id": m["id"], "name": m["name"], "kind": m["kind"], "target": m["target"]})
		}
		reply(w, 200, map[string]any{"monitors": list})
	case r.URL.Path == "/v1/mind/monitors/file" && r.Method == http.MethodGet:
		list := []any{}
		for _, m := range f.monitors {
			e := map[string]any{}
			for k, v := range m {
				if k != "id" {
					e[k] = v
				}
			}
			list = append(list, e)
		}
		reply(w, 200, map[string]any{"monitors": list})
	case r.URL.Path == "/v1/mind/monitors/file":
		var in struct {
			Monitors []map[string]any `json:"monitors"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		e := in.Monitors[0]
		if n, _ := e["interval_sec"].(float64); n > 0 && n < 30 {
			fail(w, 422, "invalid", "interval_sec cannot be 20 here. The closest this workspace takes is 30.")
			return true
		}
		if e["interval_sec"] == nil {
			e["interval_sec"] = 60
		}
		f.puts++
		e["id"] = fmt.Sprintf("mon_%d", f.puts)
		for i, m := range f.monitors {
			if m["name"] == e["name"] {
				e["id"] = m["id"]
				f.monitors = slices.Delete(f.monitors, i, i+1)
				break
			}
		}
		f.monitors = append(f.monitors, e)
		reply(w, 200, map[string]any{})
	case strings.HasPrefix(r.URL.Path, "/v1/mind/monitors/") && r.Method == http.MethodDelete:
		f.monitors = slices.DeleteFunc(f.monitors, func(m map[string]any) bool { return m["id"] == strings.TrimPrefix(r.URL.Path, "/v1/mind/monitors/") })
		reply(w, 200, map[string]any{})
	default:
		return false
	}
	return true
}

// withVerg puts the stand-in on the PATH and returns the folder it works in.
func withVerg(t *testing.T, f *fakeAPI) string {
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "verg"), []byte(fakeVerg), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_VERG_DIR", dir)
	t.Setenv("FAKE_WANT_KEY", testKey)
	f.apps.dir = dir
	return dir
}

func appConfig(spec, extra string) string {
	return fmt.Sprintf("resource \"cloudverg_app\" \"shop\" {\n  node = \"web-1\"\n  name = \"shop\"\n  spec = %q\n%s\n}\n", spec, extra)
}

func releaseConfig(commit string) string {
	return fmt.Sprintf("resource \"cloudverg_app_release\" \"shop\" {\n  node = cloudverg_app.shop.node\n  app = cloudverg_app.shop.name\n  commit = %q\n  spec_sha = cloudverg_app.shop.spec_sha\n}\n", commit)
}

func calls(dir string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, _ := os.ReadFile(filepath.Join(dir, "log"))
		if text := strings.TrimSpace(string(got)); text != strings.Join(want, "\n") {
			return fmt.Errorf("verg was called with:\n%s", text)
		}
		return os.WriteFile(filepath.Join(dir, "log"), nil, 0o600)
	}
}

const one, two = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"

func TestAppLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	dir := withVerg(t, f)
	specA, specB := "app = \"shop\"\nmemory = 256\n", "app = \"shop\"\nmemory = 512\n"
	run(t,
		resource.TestStep{Config: block(f) + appConfig("app = \"other\"\n", ""), ExpectError: regexp.MustCompile(`the\s+spec\s+is\s+for\s+the\s+app\s+"other"`)},
		resource.TestStep{Config: block(f) + appConfig("app = \"shop\"\nbroken\n", ""), ExpectError: regexp.MustCompile(`not\s+a\s+spec\s+VergShip\s+can\s+use`)},
		resource.TestStep{
			PreConfig: func() { _ = os.Remove(filepath.Join(dir, "log")) },
			Config:    block(f) + appConfig(specA, "") + releaseConfig(one),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("cloudverg_app.shop", "deploy_key", "ssh-ed25519 AAAA shop"),
				resource.TestCheckResourceAttr("cloudverg_app_release.shop", "release", "r-1111"),
				calls(dir, "app check FILE", "app create web-1 --file FILE --json", "app deploy web-1 shop --json --commit "+one)),
		},
		resource.TestStep{Config: block(f) + appConfig(specA, "") + releaseConfig(two), Check: calls(dir, "app deploy web-1 shop --json --commit "+two)},
		resource.TestStep{Config: block(f) + appConfig(specB, "") + releaseConfig(two), Check: calls(dir, "app check FILE", "app spec web-1 --file FILE --json", "app deploy web-1 shop --json --commit "+two)},
		// Someone signs another spec by hand: the next plan shows it and puts the text back. The live release was built with it, so nothing is deployed.
		resource.TestStep{
			PreConfig: func() { _ = os.WriteFile(filepath.Join(dir, "spec"), []byte("by hand"), 0o600) },
			Config:    block(f) + appConfig(specB, "") + releaseConfig(two),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("cloudverg_app.shop", plancheck.ResourceActionUpdate)}},
			Check: calls(dir, "app check FILE", "app spec web-1 --file FILE --json"),
		},
		// The app is protected: nothing is asked of verg. The release is forgotten, so the next step makes it again.
		resource.TestStep{Config: block(f), ExpectError: regexp.MustCompile(`The app is protected`)},
		resource.TestStep{Config: block(f) + appConfig(specB, "  deletion_protection = false") + releaseConfig(two), Check: calls(dir, "app deploy web-1 shop --json --commit "+two)},
		resource.TestStep{Config: block(f), Check: calls(dir, "app stop web-1 shop --json", "app remove web-1 shop --yes --json")},
	)
}

func TestAppWithoutVergAndServers(t *testing.T) {
	f := newFakeAPI(t)
	run(t, resource.TestStep{
		Config: block(f) + "data \"cloudverg_servers\" \"all\" {}\noutput \"ip\" {\n  value = data.cloudverg_servers.all.servers[0].address\n}\n",
		Check: resource.ComposeTestCheckFunc(resource.TestCheckOutput("ip", "192.0.2.7"),
			resource.TestCheckNoResourceAttr("data.cloudverg_servers.all", "servers.0.paid_through"), resource.TestCheckResourceAttr("data.cloudverg_servers.all", "servers.0.month_cents", "1500")),
	})
}

func monitorConfig(rest string) string {
	return "resource \"cloudverg_monitor\" \"home\" {\n  name = \"Home\"\n  target = \"https://shop.example.com\"\n" + rest + "\n}\n"
}

func TestMonitor(t *testing.T) {
	f := newFakeAPI(t)
	home := "cloudverg_monitor.home"
	run(t,
		resource.TestStep{Config: block(f) + monitorConfig("  kind = \"tls\"\n  keyword = \"x\""), ExpectError: regexp.MustCompile(`keyword is only for http`)},
		resource.TestStep{Config: block(f) + monitorConfig("  interval_sec = 20"), ExpectError: regexp.MustCompile(`cannot be 20 here`)},
		resource.TestStep{Config: block(f) + monitorConfig("  tags = [\"shop\"]\n  keyword = \"Cart\""), Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr(home, "interval_sec", "60"), resource.TestCheckResourceAttr(home, "kind", "http"), resource.TestCheckResourceAttr(home, "tags.#", "1"))},
		// A setting made in the console stays when Terraform changes another one, and an added slash is no change.
		resource.TestStep{
			PreConfig: func() {
				f.with(func() {
					f.apps.monitors[0]["slo_pct"] = 99.5
					f.apps.monitors[0]["target"] = "https://shop.example.com/"
				})
			},
			Config: block(f) + monitorConfig("  interval_sec = 120"),
			Check: func(*terraform.State) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				m := f.apps.monitors[0]
				if m["slo_pct"] != 99.5 || m["interval_sec"] != float64(120) || m["keyword"] != nil || m["tags"] != nil || m["id"] != "mon_1" {
					return fmt.Errorf("monitor is %v", m)
				}
				return nil
			},
		},
		resource.TestStep{ResourceName: home, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"target"}},
		resource.TestStep{PreConfig: func() { f.with(func() { f.apps.monitors = nil }) }, Config: block(f) + monitorConfig(""), Check: resource.TestCheckResourceAttrSet(home, "id")},
	)
	if len(f.apps.monitors) != 0 {
		t.Fatalf("left behind: %v", f.apps.monitors)
	}
}

func TestMonitorNameTaken(t *testing.T) {
	f := newFakeAPI(t)
	f.apps.monitors = []map[string]any{{"id": "mon_9", "name": "Home", "kind": "http", "target": "https://other.example.com"}}
	run(t, resource.TestStep{Config: block(f) + monitorConfig(""), ExpectError: regexp.MustCompile(`already there`)})
	if f.apps.monitors[0]["target"] != "https://other.example.com" || f.apps.puts != 0 {
		t.Fatalf("the other monitor changed: %v", f.apps.monitors)
	}
}
