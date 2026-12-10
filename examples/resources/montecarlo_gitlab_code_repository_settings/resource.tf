# The GitLab groups and projects Monte Carlo reads merge requests from, and
# whether it comments on them.
#
# A GitLab integration is created in the Monte Carlo app, because authorizing
# the GitLab application needs a browser. This resource then chooses what it
# covers. Monte Carlo adds a webhook to each group selected, directly or through
# one of its projects, and removes those of groups no longer selected. The
# authorizing GitLab user needs the Owner role on those groups.
#
# Each list replaces the stored one whole. Leave an argument out to keep what is
# stored, or set it to [] to empty it. A group or project GitLab does not show
# the integration fails the apply, and nothing changes.
#
# Destroying this resource restores the defaults: no groups or projects, and
# impact analysis on. The integration stays connected. To stop managing the
# settings without changing them, use `terraform state rm`.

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

variable "gitlab_integration_id" {
  type        = string
  description = "The integration's id, from the Monte Carlo app or the montecarlo_gitlab_code_repository_integration data source."
}

resource "montecarlo_gitlab_code_repository_settings" "gitlab" {
  integration_id = var.gitlab_integration_id

  # Every project in these groups, by GitLab group id.
  group_ids = ["4821"]

  # Projects picked one by one, as "<group id>/<project id>". A group is in
  # group_ids or has projects here, not both.
  projects = ["5530/77103", "5530/77104"]

  show_impact_analysis = true
}

# The integration already has settings, chosen in the app. Importing them first
# shows, in the plan, what this configuration changes.
import {
  to = montecarlo_gitlab_code_repository_settings.gitlab
  id = var.gitlab_integration_id
}
