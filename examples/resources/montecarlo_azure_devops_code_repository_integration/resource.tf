# An Azure DevOps integration, connected with a personal access token, and the
# projects and repositories Monte Carlo reads pull requests from.
#
# An integration using OAuth is created in the Monte Carlo app instead. Once it
# is connected, montecarlo_azure_devops_code_repository_settings chooses its
# projects and repositories just as below.
#
# The token needs Read on Code, Work Items and Build, and its user needs to be a
# Project Administrator in every project selected, to create the service hooks.
# See https://docs.getmontecarlo.com/docs/azure-devops.
#
# Destroying the integration deletes it in Monte Carlo, with its pull request
# history. Monte Carlo also tries to remove its service hooks from Azure DevOps.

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

resource "montecarlo_azure_devops_code_repository_integration" "azure_devops" {
  name = "Azure DevOps"

  # As in dev.azure.com/acme.
  organization = "acme"

  # Write-only, so never stored in state or a plan. Changing the token alone
  # plans nothing: bump the version to send a new one.
  personal_access_token_wo         = var.azure_devops_token
  personal_access_token_wo_version = 1
}

resource "montecarlo_azure_devops_code_repository_settings" "azure_devops" {
  integration_id = montecarlo_azure_devops_code_repository_integration.azure_devops.id

  # Every repository in this project, by Azure DevOps project id.
  project_ids = ["6e0b3f12-8c4d-4a7e-b5d9-2f1a7c3e9b40"]
}
