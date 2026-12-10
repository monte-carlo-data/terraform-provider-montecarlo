# An Opsgenie integration, which turns alerts into Opsgenie alerts.
#
# It takes the API key of an Opsgenie API integration with write access, and the
# region of your Opsgenie account. See https://docs.getmontecarlo.com/docs/opsgenie.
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

# Set it in the environment, as TF_VAR_opsgenie_api_key. Ephemeral, so it is never
# stored in the state or a plan.
variable "opsgenie_api_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "montecarlo_opsgenie_notification_integration" "opsgenie" {
  name = "Acme Opsgenie"

  # us or eu. Monte Carlo sends the key to that region only.
  region = "us"

  # Write-only, so never stored in state or a plan. Changing the key alone plans
  # nothing: bump the version to send a new one.
  api_key_wo         = var.opsgenie_api_key
  api_key_wo_version = 1
}
