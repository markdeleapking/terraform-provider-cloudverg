resource "cloudverg_vault" "code" {
  name         = "Company code"
  network      = "office"
  primary      = "git-1"
  replicas     = ["git-2", "office-nas"]
  repositories = ["website", "backend"]

  every_min                = 15
  restore_check_every_days = 30
}
