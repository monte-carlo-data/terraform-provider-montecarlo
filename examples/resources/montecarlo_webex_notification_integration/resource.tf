# A Webex integration, whose bot posts alerts to Webex spaces.
#
# Create the bot at https://developer.webex.com/my-apps/new and copy its access
# token. Then add the bot to each space alerts go to.
# See https://docs.getmontecarlo.com/docs/webex.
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

# Set it in the environment, as TF_VAR_webex_bot_token. Ephemeral, so it is never
# stored in the state or a plan.
variable "webex_bot_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "montecarlo_webex_notification_integration" "webex" {
  name = "Acme Webex"

  # Write-only, so never stored in state or a plan. Changing the token alone plans
  # nothing: bump the version to send a new one.
  bot_token_wo         = var.webex_bot_token
  bot_token_wo_version = 1
}
