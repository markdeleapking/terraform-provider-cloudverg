# Terraform provider for CloudVerg

Keep the network policy and temporary access of VergMesh in OpenTofu or Terraform. The policy part of VergMesh is called VergShield.

- `tofu plan` or `terraform plan` checks the policy against your network, runs the tests written in it, and stops on any error.
- Moving a policy from watch to enforce lists the live connections it would stop, with the rules that would let them through.
- A policy changed in the console shows up as a difference in the next plan.

## Install

The provider is installed by hand from the [GitHub release](https://github.com/markdeleapking/terraform-provider-cloudverg/releases/tag/v0.3.0). OpenTofu and Terraform use the same file, folder and source name. You need `curl` and `gpg`.

### OpenTofu

1. Download the zip for your system, the checksums, their signature and the public key. `SYSTEM` is one of `linux_amd64`, `linux_arm64`, `darwin_amd64`, `darwin_arm64`, `freebsd_amd64`, `freebsd_arm64`, `windows_amd64` and `windows_arm64`.

   ```sh
   SYSTEM=linux_amd64
   NAME=terraform-provider-cloudverg_0.3.0
   REPO=markdeleapking/terraform-provider-cloudverg
   curl -fLO "https://github.com/$REPO/releases/download/v0.3.0/${NAME}_$SYSTEM.zip"
   curl -fLO "https://github.com/$REPO/releases/download/v0.3.0/${NAME}_SHA256SUMS"
   curl -fLO "https://github.com/$REPO/releases/download/v0.3.0/${NAME}_SHA256SUMS.sig"
   curl -fLO "https://raw.githubusercontent.com/$REPO/main/signing-key-public.txt"
   ```

2. Check the signature on the checksums.

   ```sh
   gpg --import signing-key-public.txt
   gpg --verify "${NAME}_SHA256SUMS.sig" "${NAME}_SHA256SUMS"
   ```

   It must say `Good signature`, with this fingerprint:

   ```
   3F61 A814 7B8E 589D E98A  C64B 364F 08FE 3827 7E68
   ```

   gpg also warns that the key is not certified. That is normal for a key you have just imported.

3. Check the zip against the checksums. It must say `OK`.

   ```sh
   sha256sum --check --ignore-missing "${NAME}_SHA256SUMS"
   ```

   On macOS, use `shasum -a 256` in place of `sha256sum`.

4. Put the zip in the local plugin folder. Do not unpack it.

   ```sh
   PLUGINS="$HOME/.terraform.d/plugins/cloudverg.com/cloudverg/cloudverg"
   mkdir -p "$PLUGINS"
   cp "${NAME}_$SYSTEM.zip" "$PLUGINS/"
   ```

   On Windows the folder is `%APPDATA%\terraform.d\plugins\cloudverg.com\cloudverg\cloudverg`.

5. In your project folder, save this as `main.tf`. The source name matches the folders from step 4.

   ```hcl
   terraform {
     required_providers {
       cloudverg = {
         source  = "cloudverg.com/cloudverg/cloudverg"
         version = "0.3.0"
       }
     }
   }

   provider "cloudverg" {}
   ```

6. Start the project.

   ```sh
   tofu init
   ```

   It warns that the lock file covers only your own system. That is fine if everyone on the project uses the same one. If not, put the zip for each system in the plugin folder, then list them all:

   ```sh
   tofu providers lock -fs-mirror="$HOME/.terraform.d/plugins" -platform=linux_amd64 -platform=darwin_arm64
   ```

### Terraform

Follow steps 1 to 5 above, then:

```sh
terraform init
```

### Tested systems

The install is tested on Linux amd64 with OpenTofu 1.13.13 and Terraform 1.17.3. The builds for Linux arm64, macOS, Windows and FreeBSD are made from the same code but not yet tested.

## Use it

Add a policy to `main.tf`:

```hcl
resource "cloudverg_shield_policy" "office" {
  network = "office"
  policy  = file("office.policy")
  mode    = "watch"
}
```

Make an API key in the console under Settings, API keys, and pass it in the environment:

```sh
export CLOUDVERG_API_KEY=...
tofu plan
```

A key with read scope is enough to plan. Applying needs write scope.

If the network already has a policy, import it first:

```sh
tofu import cloudverg_shield_policy.office office
```

With Terraform, type `terraform` in place of `tofu`.

A vault is a resource too. VergVault, the source code part of VergKeep, copies your git repositories between your own machines:

```hcl
resource "cloudverg_vault" "code" {
  name         = "Company code"
  network      = "office"
  primary      = "git-1"
  replicas     = ["git-2"]
  repositories = ["website", "backend"]
}
```

Terraform never deletes a repository: destroying the vault only stops the copying.

An app on your own machine, the commit that is live, and a check that it answers:

```hcl
resource "cloudverg_app" "shop" {
  node = "web-1"
  name = "shop"
  spec = file("verg.toml")
}

resource "cloudverg_app_release" "shop" {
  node     = cloudverg_app.shop.node
  app      = cloudverg_app.shop.name
  commit   = "4f1c2a9d8b7e6f5a4c3b2d1e0f9a8b7c6d5e4f3a"
  spec_sha = cloudverg_app.shop.spec_sha
}

resource "cloudverg_monitor" "shop" {
  name   = "Shop"
  target = "https://shop.example.com"
}
```

A change to an app is signed with your own operator key by the `verg` command. Install and set up `verg` where you run Terraform. The provider never reads that key.
The first time, apply `cloudverg_app` alone, add its `deploy_key` to the repository, and then apply the release.
An app is protected: Terraform removes it, with its storage, only after you set `deletion_protection = false`.

`cloudverg_servers` lists your VergCloud servers. An order spends money, so you make it in the console.

Every setting is described in [docs](docs/index.md).

## Work on it

You need Go and Terraform.

```sh
make test      # unit tests against a fake API
make docs      # write docs/ again after a schema change
```

`make testacc` publishes policies to a real network, so it needs a test console. It refuses to run against cloudverg.com.
