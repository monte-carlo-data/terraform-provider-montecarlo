# How alerts behave in one Slack workspace.
#
# The workspace is connected in the Monte Carlo app, because installing the Slack
# app needs a browser. The data source finds it by its Slack team id, so this
# configuration only manages its settings.
#
# Destroying this resource restores the defaults and leaves the workspace connected.
# To stop managing the settings without changing them, run
# terraform state rm montecarlo_slack_notification_settings.acme.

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

data "montecarlo_slack_notification_integration" "acme" {
  # The Slack workspace's team id. An Enterprise Grid install is found by
  # enterprise_id instead.
  team_id = "T0123456789"
}

resource "montecarlo_slack_notification_settings" "acme" {
  integration_id = data.montecarlo_slack_notification_integration.acme.id

  # Replies in an alert's thread carry a privacy warning.
  reply_warning = true

  # Updates posted in an alert's thread stay in the thread.
  broadcast_updates = false
}
