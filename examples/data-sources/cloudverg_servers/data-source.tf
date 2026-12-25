data "cloudverg_servers" "all" {}

output "running" {
  value = { for s in data.cloudverg_servers.all.servers : s.name => s.address if s.state == "running" }
}
