package provider

import (
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const vaultName = "cloudverg_vault.code"

func vaultConfig(primary, replicas, repos, extra string) string {
	return fmt.Sprintf("resource \"cloudverg_vault\" \"code\" {\n  name = \"Code\"\n  network = \"lab\"\n  primary = %q\n  replicas = %s\n  repositories = %s\n%s\n}\n", primary, replicas, repos, extra)
}

// holds checks the machines, the primary first, and the repositories in order of their names.
func holds(f *fakeAPI, machines, repos []string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		got, want := slices.Sorted(slices.Values(f.vault.machines)), slices.Sorted(slices.Values(machines))
		kept := slices.Sorted(slices.Values(f.vault.repos))
		if f.vault.machines[0] != machines[0] || !slices.Equal(got, want) || !slices.Equal(kept, repos) {
			return fmt.Errorf("machines %v, repositories %v", f.vault.machines, kept)
		}
		return nil
	}
}

func TestVaultLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	run(t,
		resource.TestStep{
			Config: block(f) + vaultConfig("git-1", `["git-2"]`, `["web", "api"]`, "snapshot_years = 5"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(vaultName, "id", "vlt_1"),
				resource.TestCheckResourceAttr(vaultName, "mode", "follow"),
				resource.TestCheckResourceAttr(vaultName, "restore_check_every_days", "30"),
				resource.TestCheckResourceAttr(vaultName, "snapshot_years", "5"),
				holds(f, []string{"git-1", "git-2"}, []string{"api", "web"}),
			),
		},
		// Another primary that holds no copy yet, the old one goes, one repository in and one out, and a setting.
		resource.TestStep{
			Config: block(f) + vaultConfig("git-3", `["git-2"]`, `["web", "docs"]`, "snapshot_years = 5\nevery_min = 60"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(vaultName, "every_min", "60"),
				holds(f, []string{"git-3", "git-2"}, []string{"docs", "web"}),
			),
		},
		resource.TestStep{ResourceName: vaultName, ImportState: true, ImportStateId: "code", ImportStateVerify: true},
	)
	if f.vault.on || f.vault.made != 1 {
		t.Fatalf("on %v, made %d", f.vault.on, f.vault.made)
	}
}

// Issues the console keeps beside a repository are its own: Terraform neither shows a change nor takes them out.
func TestVaultLeavesIssuesAlone(t *testing.T) {
	f := newFakeAPI(t)
	c := block(f) + vaultConfig("git-1", "[]", `["web"]`, "")
	run(t,
		resource.TestStep{Config: c},
		resource.TestStep{
			PreConfig:        func() { f.with(func() { f.vault.repos = append(f.vault.repos, "web.meta") }) },
			Config:           c,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
		resource.TestStep{Config: block(f) + vaultConfig("git-1", "[]", `["web", "api"]`, ""), Check: holds(f, []string{"git-1"}, []string{"api", "web", "web.meta"})},
	)
}

// A change made in the console is seen and put back. A vault that was stopped there is made again.
func TestVaultDrift(t *testing.T) {
	f := newFakeAPI(t)
	c := block(f) + vaultConfig("git-1", `["git-2"]`, `["web"]`, "every_min = 30")
	run(t,
		resource.TestStep{Config: c},
		resource.TestStep{
			PreConfig: func() { f.with(func() { f.vault.every, f.vault.repos = 5, []string{"web", "extra"} }) },
			Config:    c,
			Check:     resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(vaultName, "every_min", "30"), holds(f, []string{"git-1", "git-2"}, []string{"web"})),
		},
		resource.TestStep{PreConfig: func() { f.with(func() { f.vault.on = false }) }, Config: c, Check: holds(f, []string{"git-1", "git-2"}, []string{"web"})},
	)
	if f.vault.made != 2 {
		t.Fatalf("made %d", f.vault.made)
	}
}

func TestVaultRefuses(t *testing.T) {
	f := newFakeAPI(t)
	for want, c := range map[string]string{
		"also a copy":              vaultConfig("git-1", `["git-1"]`, `["web"]`, ""),
		"repositories":             vaultConfig("git-1", "[]", `["../web"]`, ""),
		"every_min":                vaultConfig("git-1", "[]", `["web"]`, "every_min = 2"),
		"restore_check_every_days": vaultConfig("git-1", "[]", `["web"]`, "restore_check_every_days = 14"),
	} {
		run(t, resource.TestStep{Config: block(f) + c, ExpectError: regexp.MustCompile(want)})
	}
	if len(f.vault.writes) != 0 {
		t.Fatalf("wrote %v", f.vault.writes)
	}
}
