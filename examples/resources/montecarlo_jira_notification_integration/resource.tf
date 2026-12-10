# A Jira integration, which turns alerts into Jira tickets.
#
# It signs in with an API token, as the Jira user named below. The token has that
# user's permissions, so the user needs Create Issue in every project alerts go to.
# See https://docs.getmontecarlo.com/docs/jira.
#
# Destroying it deletes the integration in Monte Carlo. That is refused while a
# notification channel still sends to it: change those channels first.

terraform {
  # Write-only arguments need Terraform 1.11 or later.
  required_version = ">= 1.11"

  required_providers {
    montecarlo = {
      source = "monte-carlo-data/montecarlo"
    }
  }
}

provider "montecarlo" {
  # Credentials come from the environment or from the Monte Carlo CLI's profile.
  # See the provider documentation for the alternatives.
}

# Set it in the environment, as TF_VAR_jira_api_token. Ephemeral, so it is never
# stored in the state or a plan.
variable "jira_api_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "montecarlo_jira_notification_integration" "jira" {
  name       = "Acme Jira"
  server_url = "https://acme.atlassian.net"

  # BASIC signs in with this user and the token. TOKEN takes a personal access
  # token alone, with no username.
  auth_type = "BASIC"
  username  = "monte-carlo@acme.com"

  # Write-only, so never stored in state or a plan. Changing the token alone plans
  # nothing: bump the version to send a new one.
  token_wo         = var.jira_api_token
  token_wo_version = 1

  # Fields Monte Carlo fills in on every ticket it creates, keyed by Jira field id.
  default_ticket_fields = jsonencode({
    labels = ["monte-carlo"]
  })

  # A ticket moved to Done marks its alert fixed.
  status_mappings = jsonencode([
    {
      jira_status       = ["Done"]
      incident_feedback = "FIXED"
    },
  ])
}
