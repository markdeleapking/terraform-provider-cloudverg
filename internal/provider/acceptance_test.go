package provider

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The acceptance test publishes policies. It runs only with TF_ACC=1, and only against a test console.
func TestAccShield(t *testing.T) {
	network := os.Getenv("CLOUDVERG_TEST_NETWORK")
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			if network == "" || os.Getenv(envKey) == "" || os.Getenv(envURL) == "" {
				t.Fatal("Set CLOUDVERG_API_URL, CLOUDVERG_API_KEY and CLOUDVERG_TEST_NETWORK.")
			}
			u, err := url.Parse(os.Getenv(envURL))
			if err != nil || u.Hostname() == "cloudverg.com" || strings.HasSuffix(u.Hostname(), ".cloudverg.com") {
				t.Fatal("This test changes network policy. Point it at a test console, not the hosted one.")
			}
		},
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: accConfig(network, "nonsense here", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`The policy has an error`)},
			{Config: accConfig(network, "allow tag:web -> tag:db tcp/5432", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("cloudverg_shield_policy.acc", "mode", "watch"),
				resource.TestCheckResourceAttr("cloudverg_shield_access_grant.acc", "state", "active"),
				resource.TestCheckResourceAttr("data.cloudverg_network.acc", "slug", network))},
			{Config: accConfig(network, "allow tag:web -> tag:db tcp/5432, tcp/6379", "enforce"), Check: resource.TestCheckResourceAttr("cloudverg_shield_policy.acc", "mode", "enforce")},
			{ResourceName: "cloudverg_shield_policy.acc", ImportState: true, ImportStateId: network, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"on_destroy"}},
			{ResourceName: "cloudverg_shield_access_grant.acc", ImportState: true, ImportStateVerify: true, ImportStateIdFunc: func(s *terraform.State) (string, error) {
				return network + "/" + s.RootModule().Resources["cloudverg_shield_access_grant.acc"].Primary.ID, nil
			}},
		},
	})
}

func accConfig(network, policy, mode string) string {
	if mode == "" {
		mode = modeWatch
	}
	return fmt.Sprintf(`
data "cloudverg_network" "acc" { slug = %[1]q }

resource "cloudverg_shield_policy" "acc" {
  network    = data.cloudverg_network.acc.slug
  policy     = %[2]q
  mode       = %[3]q
  on_destroy = "watch"
}

resource "cloudverg_shield_access_grant" "acc" {
  network  = cloudverg_shield_policy.acc.network
  from     = "tag:web"
  to       = "tag:db"
  ports    = "tcp/22"
  reason   = "Acceptance test"
  duration = "1h"
}
`, network, policy, mode)
}

// A monitor on a test console, made, changed and removed.
func TestAccMonitor(t *testing.T) {
	const name = "cloudverg_monitor.acc"
	config := func(rest string) string {
		return "resource \"cloudverg_monitor\" \"acc\" {\n  name = \"terraform acceptance\"\n  target = \"https://example.com\"\n" + rest + "\n}\ndata \"cloudverg_servers\" \"all\" {}\n"
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: config("  interval_sec = 300\n  keyword = \"Example\"\n  tags = [\"acc\", \"shop\"]"), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name, "interval_sec", "300"), resource.TestCheckResourceAttr(name, "tags.#", "2"), resource.TestCheckResourceAttr("data.cloudverg_servers.all", "servers.#", "0"))},
			{Config: config("  interval_sec = 600\n  public = true"), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(name, "public", "true"), resource.TestCheckNoResourceAttr(name, "keyword"))},
			{ResourceName: name, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"target"}},
		},
	})
}
