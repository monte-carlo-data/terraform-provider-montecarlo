# A PagerDuty integration, which turns alerts into PagerDuty incidents.
#
# It takes the integration key of a service's Events API v2 integration, or the
# routing key of an Event Orchestration. Monte Carlo can only check the key's
# format until an alert is sent. See https://docs.getmontecarlo.com/docs/pagerduty.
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

# Set them in the environment, as TF_VAR_pagerduty_routing_key and
# TF_VAR_pagerduty_webhook_secret. Ephemeral, so they are never stored in the state
# or a plan.
variable "pagerduty_routing_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "pagerduty_webhook_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "montecarlo_pagerduty_notification_integration" "pagerduty" {
  name = "Acme PagerDuty"

  # Write-only, so never stored in state or a plan. Changing the key alone plans
  # nothing: bump the version to send a new one.
  routing_key_wo         = var.pagerduty_routing_key
  routing_key_wo_version = 1

  # Acknowledging or resolving the incident in PagerDuty updates its alert. Point a
  # PagerDuty webhook subscription at webhook_url, below, and give Monte Carlo the
  # subscription's secret so it can check each event's signature.
  webhook_enabled           = true
  webhook_secret_wo         = var.pagerduty_webhook_secret
  webhook_secret_wo_version = 1
}

# Where the PagerDuty webhook subscription sends its events.
output "pagerduty_webhook_url" {
  value     = montecarlo_pagerduty_notification_integration.pagerduty.webhook_url
  sensitive = true
}
