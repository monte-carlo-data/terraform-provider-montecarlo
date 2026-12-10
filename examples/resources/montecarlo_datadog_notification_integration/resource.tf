# A Datadog integration, which turns alerts into Datadog incidents.
#
# It takes an API key, which says which Datadog account the requests belong to, and
# an application key, which carries the permissions of the user or service account
# that created it. The application key needs the user_access_read, incident_write,
# teams_read and apm_service_catalog_read scopes.
# See https://docs.getmontecarlo.com/docs/datadog.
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

# Set them in the environment, as TF_VAR_datadog_api_key and
# TF_VAR_datadog_application_key. Ephemeral, so they are never stored in the state
# or a plan.
variable "datadog_api_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "datadog_application_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "montecarlo_datadog_notification_integration" "datadog" {
  name = "Acme Datadog"

  # Your Datadog site, such as datadoghq.com, datadoghq.eu or us5.datadoghq.com.
  site = "datadoghq.com"

  # Write-only, so never stored in state or a plan. Changing a key alone plans
  # nothing: bump its version to send a new one.
  api_key_wo                 = var.datadog_api_key
  api_key_wo_version         = 1
  application_key_wo         = var.datadog_application_key
  application_key_wo_version = 1

  # Fields Monte Carlo fills in on every incident it creates, keyed by field name.
  default_incident_fields = jsonencode({
    severity = "SEV-3"
  })
}
