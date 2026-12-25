resource "cloudverg_monitor" "shop" {
  name         = "Shop"
  target       = "https://shop.example.com"
  interval_sec = 60
  keyword      = "Add to cart"
  tags         = ["shop"]
}
