# A data-lake warehouse whose main connection reads a Glue catalog.
#
# Glue credentials authenticate to AWS in one of two ways, chosen by
# `auth_type`:
#
# - `iam_assume_role`, the default when `auth_type` is omitted: Monte Carlo
#   assumes `assumable_role`, a role in your AWS account.
# - `iam`: the collection agent uses its own AWS role, with no role to assume,
#   so grant that role the Glue reads and S3 bucket listing. The deployment
#   needs an AWS collection agent, direct or proxied; on any other deployment, a
#   generic agent included, the API refuses the connection. With a generic
#   agent, use `montecarlo_self_hosted_aws_credentials` instead, with no role in
#   the secret.
#
# With `iam`, leave `assumable_role` and `external_id` out. Terraform does not
# check that combination when it plans; the API refuses it when it applies.
#
# See https://docs.getmontecarlo.com/docs/glue for the role's permissions.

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

# The `montecarlo_warehouse` example shows the deployment and agent behind
# `deployment_id`.
resource "montecarlo_warehouse" "lake" {
  name          = "production-lake"
  type          = "data-lake"
  deployment_id = "<deployment id, from the Monte Carlo app>"
}

# Monte Carlo assumes a role in your account. Omitting `auth_type` means the
# same thing.
resource "montecarlo_glue_credentials" "assume_role" {
  auth_type      = "iam_assume_role"
  assumable_role = "arn:aws:iam::123456789012:role/monte-carlo-glue"

  # Only if the role's trust policy requires one.
  # external_id = "..."

  # AWS region of the catalog. Omit it to use the deployment's own region.
  aws_region = "us-east-1"
}

# Or the collection agent uses its own AWS role.
resource "montecarlo_glue_credentials" "agent_role" {
  auth_type  = "iam"
  aws_region = "us-east-1"
}

# The connection's type comes from the credentials, and has to fit the
# warehouse's type.
resource "montecarlo_connection" "glue" {
  name           = "production-glue"
  warehouse_id   = montecarlo_warehouse.lake.id
  credentials_id = montecarlo_glue_credentials.agent_role.id
}

output "connection_id" {
  description = "Id of the connection."
  value       = montecarlo_connection.glue.id
}
