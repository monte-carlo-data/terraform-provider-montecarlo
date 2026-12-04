# A Redshift connection with credentials Monte Carlo stores: the warehouse, the
# credentials, and the connection that joins them.
#
# Redshift credentials authenticate in one of three ways, chosen by `auth_type`:
#
# - `password`: a database user and its password. New credentials with no
#   `auth_type` use it. To switch existing credentials from an IAM mode back to
#   `password`, set `auth_type = "password"`: removing `auth_type` from the
#   configuration keeps the mode already stored.
# - `iam`: the collection agent's own AWS role, through temporary Redshift
#   credentials. The connection's deployment needs an AWS collection agent: the
#   API refuses a connection that uses these credentials on any other
#   deployment, a generic agent included. With a generic agent, use one of the
#   self-hosted credentials resources instead.
# - `iam_assume_role`: Monte Carlo assumes `assumable_role`, a role in your AWS
#   account, with `external_id` if its trust policy requires one.
#
# With either IAM mode, `user` is optional and the password is left out.
# `cluster_identifier` (provisioned) or `workgroup_name` (Serverless), never
# both, and `aws_region` are read from a standard Redshift host; set them when
# the host is a PrivateLink or custom endpoint. Terraform does not check which
# arguments go with which mode when it plans; the API refuses a combination
# that does not fit when it applies.
#
# To keep the password in your own store instead, use one of the self-hosted
# credentials resources.
#
# See https://docs.getmontecarlo.com/docs/redshift for creating the user and
# granting it the reads Monte Carlo needs.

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

# The `montecarlo_warehouse` example shows the deployment and agent behind
# `deployment_id`.
resource "montecarlo_warehouse" "redshift" {
  name          = "production-redshift"
  type          = "redshift"
  deployment_id = "<deployment id, from the Monte Carlo app>"
}

# A database user and its password.
resource "montecarlo_redshift_credentials" "redshift" {
  auth_type = "password"

  host    = "examplecluster.abc123xyz789.us-east-1.redshift.amazonaws.com"
  port    = 5439
  db_name = "analytics"
  user    = "monte_carlo"

  # In a real configuration, pass the password from a sensitive variable or a
  # secret store rather than a literal in a committed file.
  #
  # Write-only, so never stored in state or a plan. Changing it alone plans
  # nothing: bump the version with it.
  password_wo         = "..."
  password_wo_version = 1

  # The ssl_* arguments set how the connection uses TLS. Omit them for the
  # defaults.
  # ssl_verify_identity = true
  # ssl_ca_data         = file("${path.module}/redshift-ca.pem")
}

# Or the collection agent's own AWS role, for a Serverless workgroup behind a
# custom endpoint.
resource "montecarlo_redshift_credentials" "agent_role" {
  auth_type      = "iam"
  host           = "redshift.internal.example.com"
  port           = 5439
  db_name        = "analytics"
  user           = "monte_carlo"
  aws_region     = "us-east-1"
  workgroup_name = "analytics"
}

# Or a role in your AWS account that Monte Carlo assumes.
resource "montecarlo_redshift_credentials" "assume_role" {
  auth_type      = "iam_assume_role"
  assumable_role = "arn:aws:iam::123456789012:role/monte-carlo-redshift"

  # Only if the role's trust policy requires one.
  # external_id = "..."

  host    = "examplecluster.abc123xyz789.us-east-1.redshift.amazonaws.com"
  port    = 5439
  db_name = "analytics"
}

# The connection's type comes from the credentials, and has to fit the
# warehouse's type.
resource "montecarlo_connection" "redshift" {
  name           = "production-redshift"
  warehouse_id   = montecarlo_warehouse.redshift.id
  credentials_id = montecarlo_redshift_credentials.redshift.id
}

output "connection_id" {
  description = "Id of the connection."
  value       = montecarlo_connection.redshift.id
}

output "connection_type" {
  description = "What the connection reaches, taken from the credentials."
  value       = montecarlo_connection.redshift.connection_type
}
