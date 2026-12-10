# An Azure DevOps integration, which turns alerts into Azure DevOps work items.
#
# It connects with a personal access token. The token needs Read & write on Work
# Items in every project alerts go to.
# See https://docs.getmontecarlo.com/docs/azure-devops-work-items.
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

# Set it in the environment, as TF_VAR_azure_devops_token. Ephemeral, so it is
# never stored in the state or a plan.
variable "azure_devops_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "montecarlo_azure_devops_notification_integration" "azure_devops" {
  name = "Acme Azure DevOps"

  # As in dev.azure.com/acme.
  organization = "acme"

  # Write-only, so never stored in state or a plan. Changing the token alone plans
  # nothing: bump the version to send a new one.
  personal_access_token_wo         = var.azure_devops_token
  personal_access_token_wo_version = 1
}
