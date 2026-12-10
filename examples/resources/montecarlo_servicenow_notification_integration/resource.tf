# A ServiceNow integration, which turns alerts into incidents on your instance.
#
# ServiceNow needs the Enterprise tier or higher in Monte Carlo. The user it signs
# in as needs the permissions listed at https://docs.getmontecarlo.com/docs/servicenow.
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

# Set it in the environment, as TF_VAR_servicenow_password. Ephemeral, so it is
# never stored in the state or a plan.
variable "servicenow_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "montecarlo_servicenow_notification_integration" "servicenow" {
  name = "Acme ServiceNow"

  # As in acme.service-now.com.
  instance_name = "acme"

  # USERNAME_PASSWORD signs in as this user. OAUTH_CLIENT_CREDENTIALS takes
  # oauth_client_id and oauth_client_secret_wo instead.
  auth_type = "USERNAME_PASSWORD"
  username  = "monte_carlo"

  # Write-only, so never stored in state or a plan. Changing the password alone
  # plans nothing: bump the version to send a new one.
  password_wo         = var.servicenow_password
  password_wo_version = 1

  # False creates events, which ServiceNow can promote to incidents.
  create_incidents = true

  # Fields Monte Carlo fills in on every incident it creates, keyed by field name.
  default_incident_fields = jsonencode({
    urgency = "2"
  })
}
