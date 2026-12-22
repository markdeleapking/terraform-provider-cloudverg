resource "cloudverg_shield_access_grant" "report_fix" {
  network  = "office"
  from     = "node:anna-laptop"
  to       = "tag:db"
  ports    = "tcp/5432"
  reason   = "Fix the month-end report"
  duration = "8h"
}
