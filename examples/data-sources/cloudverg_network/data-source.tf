data "cloudverg_network" "office" {
  slug = "office"
}

output "office_range" {
  value = data.cloudverg_network.office.address_range
}
