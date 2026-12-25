resource "cloudverg_app_release" "shop" {
  node     = cloudverg_app.shop.node
  app      = cloudverg_app.shop.name
  commit   = "4f1c2a9d8b7e6f5a4c3b2d1e0f9a8b7c6d5e4f3a"
  spec_sha = cloudverg_app.shop.spec_sha
}
