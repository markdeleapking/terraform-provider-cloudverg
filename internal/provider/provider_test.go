package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"cloudverg": providerserver.NewProtocol6WithError(New("test")()),
}

const (
	policyName = "cloudverg_shield_policy.lab"
	grantName  = "cloudverg_shield_access_grant.help"
)

func block(f *fakeAPI) string {
	return fmt.Sprintf("provider \"cloudverg\" {\n  api_url = %q\n  api_key = %q\n}\n", f.URL, testKey)
}

func policyConfig(text, extra string) string {
	return fmt.Sprintf("resource \"cloudverg_shield_policy\" \"lab\" {\n  network = \"lab\"\n  policy = %q\n%s\n}\n", text, extra)
}

const grantConfig = `
resource "cloudverg_shield_access_grant" "help" {
  network  = "lab"
  from     = "node:laptop"
  to       = "tag:db"
  ports    = "tcp/5432"
  reason   = "Fix the report"
  duration = "8h"
}
`

func run(t *testing.T, steps ...resource.TestStep) {
	t.Helper()
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
}

func expect(t *testing.T, f *fakeAPI, publishes int, mode string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.publishes != publishes || f.mode != mode {
			return fmt.Errorf("got %d publishes in %s mode, want %d in %s", f.publishes, f.mode, publishes, mode)
		}
		return nil
	}
}

const good = "allow tag:web -> tag:db tcp/5432\n"

func TestPolicyLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	run(t,
		resource.TestStep{
			Config: block(f) + policyConfig(good, ""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(policyName, "version", "1"),
				resource.TestCheckResourceAttr(policyName, "mode", "watch"),
				resource.TestCheckResourceAttrSet(policyName, "published_at"),
				expect(t, f, 1, "watch"),
			),
		},
		// A note alone publishes nothing.
		resource.TestStep{Config: block(f) + policyConfig(good, `note = "Ticket 12"`), Check: expect(t, f, 1, "watch")},
		resource.TestStep{
			Config: block(f) + policyConfig(good, `mode = "enforce"`),
			Check:  resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(policyName, "version", "2"), expect(t, f, 2, "enforce")),
		},
		resource.TestStep{ResourceName: policyName, ImportState: true, ImportStateId: "lab", ImportStateVerify: true},
	)
	if f.version != 2 || f.mode != "enforce" {
		t.Fatalf("destroy with on_destroy keep changed the policy: version %d, %s", f.version, f.mode)
	}
}

func TestPolicyDestroyToWatch(t *testing.T) {
	f := newFakeAPI(t)
	run(t, resource.TestStep{Config: block(f) + policyConfig(good, "mode = \"enforce\"\non_destroy = \"watch\"")})
	if f.mode != "watch" || f.text != good {
		t.Fatalf("got %s with %q", f.mode, f.text)
	}
}

func TestPolicyBadTextFailsThePlan(t *testing.T) {
	f := newFakeAPI(t)
	run(t,
		resource.TestStep{Config: block(f) + policyConfig(good+"bad line", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`Line 2: This line is not a rule`)},
		resource.TestStep{Config: block(f) + policyConfig("test fails", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`Expected allow, got deny`)},
	)
	if f.publishes != 0 {
		t.Fatal("a bad policy was published")
	}
}

func TestPolicyDropsNeedConfirming(t *testing.T) {
	f := newFakeAPI(t)
	narrow := "allow tag:narrow -> tag:db tcp/5432"
	run(t,
		resource.TestStep{Config: block(f) + policyConfig(narrow, `mode = "enforce"`), PlanOnly: true, ExpectError: regexp.MustCompile(`(?s)web-1 -> db-1 tcp/6379.*allow node:web-1`)},
		resource.TestStep{Config: block(f) + policyConfig(narrow, "mode = \"enforce\"\nconfirm_drops = true"), Check: expect(t, f, 1, "enforce")},
	)
}

func TestPolicyChangedOutside(t *testing.T) {
	f := newFakeAPI(t)
	cfg := block(f) + policyConfig(good, "")
	run(t,
		resource.TestStep{Config: cfg},
		// The same text with other line endings is not a change.
		resource.TestStep{PreConfig: func() { f.with(func() { f.version, f.text = 2, "allow tag:web -> tag:db tcp/5432\r\n" }) }, Config: cfg, PlanOnly: true},
		resource.TestStep{
			PreConfig:        func() { f.with(func() { f.version, f.text = 3, "allow tag:ops -> tag:db tcp/22" }) },
			Config:           cfg,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(policyName, plancheck.ResourceActionUpdate)}},
			Check:            resource.TestCheckResourceAttr(policyName, "version", "4"),
		},
	)
	if f.text != good {
		t.Fatalf("the policy was not put back: %q", f.text)
	}
}

func TestPolicyDoesNotReplaceAnother(t *testing.T) {
	f := newFakeAPI(t)
	f.version, f.text = 7, "allow tag:ops -> tag:db tcp/22"
	run(t, resource.TestStep{Config: block(f) + policyConfig(good, ""), PlanOnly: true, ExpectError: regexp.MustCompile(`already has a different policy`)})
	if f.publishes != 0 {
		t.Fatal("another policy was replaced")
	}
}

func TestPolicyWaitsForApproval(t *testing.T) {
	f := newFakeAPI(t)
	f.approvals = true
	cfg := block(f) + policyConfig(good, "")
	run(t,
		resource.TestStep{Config: cfg, Check: resource.TestCheckResourceAttr(policyName, "pending_approval_id", "ap_1")},
		resource.TestStep{Config: cfg, PlanOnly: true},
		// Turned down: a new note asks again.
		resource.TestStep{Config: block(f) + policyConfig(good, `note = "Again"`), Check: resource.TestCheckResourceAttr(policyName, "pending_approval_id", "ap_2")},
		resource.TestStep{PreConfig: f.approve, Config: block(f) + policyConfig(good, `note = "Again"`), PlanOnly: true},
		resource.TestStep{RefreshState: true, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(policyName, "version", "1"),
			resource.TestCheckNoResourceAttr(policyName, "pending_approval_id"))},
	)
}

func TestGrantLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	f.version, f.text = 1, good
	cfg := block(f) + grantConfig
	run(t,
		resource.TestStep{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(grantName, "state", "active"), resource.TestCheckResourceAttrSet(grantName, "expires_at"))},
		resource.TestStep{ResourceName: grantName, ImportState: true, ImportStateVerify: true, ImportStateIdFunc: func(s *terraform.State) (string, error) {
			return "lab/" + s.RootModule().Resources[grantName].Primary.ID, nil
		}},
		// Revoked in the console: Terraform must not hand the access out again.
		resource.TestStep{PreConfig: func() { f.with(func() { f.grants[0]["state"] = "revoked" }) }, Config: cfg, PlanOnly: true},
	)
	if len(f.grants) != 1 {
		t.Fatalf("got %d grants, want 1", len(f.grants))
	}
}

func TestGrantDestroyRevokes(t *testing.T) {
	f := newFakeAPI(t)
	f.version, f.text = 1, good
	run(t, resource.TestStep{Config: block(f) + grantConfig})
	if f.grants[0]["state"] != "revoked" {
		t.Fatalf("got %v", f.grants[0]["state"])
	}
}

func TestNetworkDataSource(t *testing.T) {
	f := newFakeAPI(t)
	run(t,
		resource.TestStep{Config: block(f) + `data "cloudverg_network" "lab" { slug = "lab" }`, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.cloudverg_network.lab", "address_range", "192.0.2.0/24"),
			resource.TestCheckNoResourceAttr("data.cloudverg_network.lab", "mtu"))},
		resource.TestStep{Config: block(f) + `data "cloudverg_network" "lab" { slug = "nope" }`, ExpectError: regexp.MustCompile(`No network with that name`)},
	)
}

func TestProviderSettings(t *testing.T) {
	f := newFakeAPI(t)
	data := `data "cloudverg_network" "lab" { slug = "lab" }`
	t.Setenv(envKey, "")
	t.Setenv(envURL, "")
	run(t, resource.TestStep{Config: data, ExpectError: regexp.MustCompile(`No API key`)})
	t.Setenv(envKey, testKey)
	t.Setenv(envURL, f.URL)
	run(t, resource.TestStep{Config: data, Check: resource.TestCheckResourceAttr("data.cloudverg_network.lab", "id", "net_1")})
}
