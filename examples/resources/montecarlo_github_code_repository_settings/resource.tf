# Whether Monte Carlo comments on a GitHub integration's pull requests.
#
# A GitHub integration is created in the Monte Carlo app, by installing the Monte
# Carlo GitHub app. GitHub decides which repositories the app reads, under the
# app's settings in GitHub, so this resource holds only the impact analysis
# setting: the comment listing the tables and reports a pull request affects.
#
# Destroying this resource turns impact analysis back on. The integration stays
# connected. To stop managing the setting without changing it, use
# `terraform state rm`.

terraform {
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

variable "github_integration_id" {
  type        = string
  description = "The integration's id, from the Monte Carlo app or the montecarlo_github_code_repository_integration data source."
}

resource "montecarlo_github_code_repository_settings" "github" {
  integration_id       = var.github_integration_id
  show_impact_analysis = false
}
