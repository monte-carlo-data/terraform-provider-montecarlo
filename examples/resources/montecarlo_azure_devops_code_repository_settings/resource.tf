# The Azure DevOps projects and repositories Monte Carlo reads pull requests
# from.
#
# Monte Carlo adds and removes service hooks on Azure DevOps to match. The
# integration's user needs to be a Project Administrator in every project
# selected, directly or through one of its repositories, to create them.
#
# Each list replaces the stored one whole. Leave an argument out to keep what is
# stored, or set it to [] to empty it. A project or repository Azure DevOps does
# not have fails the apply, and nothing changes, as does selecting a project
# together with one of its own repositories.
#
# Destroying this resource selects nothing, and Monte Carlo removes its service
# hooks. The integration stays connected. To stop managing the selection without
# changing it, use `terraform state rm`.
#
# The integration can be one created in the Monte Carlo app, with OAuth or a
# token, or with montecarlo_azure_devops_code_repository_integration.

terraform {
  # A variable in an import block's id needs Terraform 1.6 or later.
  required_version = ">= 1.6"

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

variable "azure_devops_integration_id" {
  type        = string
  description = "The integration's id, from the Monte Carlo app or the montecarlo_azure_devops_code_repository_integration resource or data source."
}

resource "montecarlo_azure_devops_code_repository_settings" "azure_devops" {
  integration_id = var.azure_devops_integration_id

  # Every repository in these projects, by Azure DevOps project id.
  project_ids = ["6e0b3f12-8c4d-4a7e-b5d9-2f1a7c3e9b40"]

  # Repositories picked one by one, as "<project id>/<repository id>", in
  # projects not listed above.
  repositories = [
    "5d2f7c8e-1b3a-4e6d-9f20-7c4b8a1e3d56/c81d5a3e-0f6b-4b92-a7e4-93d2b6f1e058",
  ]
}

# The integration already has a selection. Importing it first shows, in the
# plan, what this configuration changes.
import {
  to = montecarlo_azure_devops_code_repository_settings.azure_devops
  id = var.azure_devops_integration_id
}
