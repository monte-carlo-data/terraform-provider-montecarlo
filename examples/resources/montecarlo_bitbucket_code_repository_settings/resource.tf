# The Bitbucket Cloud repositories Monte Carlo reads pull requests from.
#
# A Bitbucket integration is created in the Monte Carlo app, because authorizing
# Monte Carlo in Bitbucket needs a browser. This resource then chooses its
# repositories. Monte Carlo adds a webhook to each repository selected and
# removes those of repositories no longer selected.
#
# The list replaces the stored one whole. Leave it out to keep what is stored, or
# set it to [] to empty it. A repository or workspace Bitbucket does not show the
# integration fails the apply, and nothing changes.
#
# Destroying this resource selects no repositories. The integration stays
# connected. To stop managing the selection without changing it, use
# `terraform state rm`.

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

variable "bitbucket_integration_id" {
  type        = string
  description = "The integration's id, from the Monte Carlo app or the montecarlo_bitbucket_code_repository_integration data source."
}

resource "montecarlo_bitbucket_code_repository_settings" "bitbucket" {
  integration_id = var.bitbucket_integration_id

  # "<workspace>/<repository uuid>", the uuid in braces as Bitbucket writes it.
  repositories = [
    "acme/{3f1c0d9e-2b74-4856-9a1f-0c2d4e6f8a10}",
    "acme/{8b2e4f60-7d13-4a5c-b9e8-1f0a3c5d7e92}",
  ]
}

# The integration already has repositories, chosen in the app. Importing them
# first shows, in the plan, what this configuration changes.
import {
  to = montecarlo_bitbucket_code_repository_settings.bitbucket
  id = var.bitbucket_integration_id
}
