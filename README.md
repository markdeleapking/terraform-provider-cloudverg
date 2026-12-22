# Terraform provider for CloudVerg

Keep VergShield network policy and temporary access in Terraform.

- `terraform plan` checks the policy against your network, runs the tests written in it, and stops on any error.
- Moving a policy from watch to enforce lists the live connections it would stop, with the rules that would let them through.
- A policy changed in the console shows up as a difference in the next plan.

## Use it

```hcl
terraform {
  required_providers {
    cloudverg = {
      source  = "markdeleapking/cloudverg"
      version = "~> 0.1"
    }
  }
}

provider "cloudverg" {}

resource "cloudverg_shield_policy" "office" {
  network = "office"
  policy  = file("office.policy")
  mode    = "watch"
}
```

Make an API key in the console under Settings, API keys, and pass it in the environment:

```sh
export CLOUDVERG_API_KEY=...
terraform plan
```

A key with read scope is enough to plan. Applying needs write scope.

If the network already has a policy, import it first:

```sh
terraform import cloudverg_shield_policy.office office
```

Every setting is described in [docs](docs/index.md).

## Work on it

You need Go and Terraform.

```sh
make test      # unit tests against a fake API
make docs      # write docs/ again after a schema change
```

`make testacc` publishes policies to a real network, so it needs a test console. It refuses to run against cloudverg.com.
