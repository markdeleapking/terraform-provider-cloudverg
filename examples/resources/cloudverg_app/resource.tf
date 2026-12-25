resource "cloudverg_app" "shop" {
  node = "web-1"
  name = "shop"
  spec = file("${path.module}/verg.toml")
}

# Add this key to the repository as a read-only deploy key.
output "shop_deploy_key" {
  value = cloudverg_app.shop.deploy_key
}
