data "cloudverg_network" "office" {
  slug = "office"
}

resource "cloudverg_shield_policy" "office" {
  network = data.cloudverg_network.office.slug
  policy  = file("${path.module}/office.policy")

  # Start with watch. Change to enforce once the plan lists no connection you need.
  mode = "watch"
  note = "Web servers may reach the database"
}
