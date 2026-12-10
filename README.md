# terraform-provider-montecarlo

The official Terraform provider for Monte Carlo. It manages the deployments, collection agents
and collection data stores that connect your environment to
[Monte Carlo](https://docs.getmontecarlo.com/docs/platform-architecture), and the warehouses,
credentials and connections that run through them.

## Status

The provider is in **beta** and versioned `0.x`. Patch releases are frequent, one for each update
to the API it is generated from. A new minor version can carry breaking
changes, so pin the minor version:

```hcl
terraform {
  required_version = ">= 1.11"

  required_providers {
    montecarlo = {
      source  = "monte-carlo-data/montecarlo"
      version = "~> 0.3.0"
    }
  }
}
```

> There are community providers with the same name. This one is published as
> `monte-carlo-data/montecarlo` — check the source when adding it.

Requires Terraform 1.11 or later, the first release with write-only arguments; see
[Secrets](#secrets). An older Terraform fails with an error when given a secret, rather than
storing it.

## Usage

The configuration below is
[`examples/resources/montecarlo_aws_collection_agent/`](examples/resources/montecarlo_aws_collection_agent)
without its comments and
outputs, so that directory can be run as-is.

```hcl
terraform {
  required_providers {
    montecarlo = {
      source = "monte-carlo-data/montecarlo"
    }
  }
}

provider "montecarlo" {
  endpoint = "https://api.getmontecarlo.com"
}

resource "montecarlo_deployment" "agent" {
  name             = "production"
  type             = "COLLECTION_AGENT"
  runtime_platform = "AWS"
}

# https://registry.terraform.io/modules/monte-carlo-data/mcd-agent/aws
module "mcd_agent" {
  source  = "monte-carlo-data/mcd-agent/aws"
  version = "~> 1.0"

  region = "us-east-1"

  # The external id the deployment minted. Without the provider, this is the value you would
  # copy out of the Monte Carlo UI by hand.
  external_id = montecarlo_deployment.agent.aws_external_id
}

resource "montecarlo_aws_collection_agent" "agent" {
  deployment_id       = montecarlo_deployment.agent.id
  lambda_function_arn = module.mcd_agent.mcd_agent_function_arn
  role_arn            = module.mcd_agent.mcd_agent_invoker_role_arn
}
```

Creating the deployment mints an external id that the agent's assumable role has to trust. So
the deployment comes first, the agent module takes that id as an input, and the agent registers
onto the deployment using the module's outputs — the three blocks above, in that order.

## Resources and data sources

The deployment, and the agents and data stores that register onto it:

| Resource | Manages |
|----------|---------|
| `montecarlo_deployment` | A deployment: what a collection agent or data store registers onto. Mints `aws_external_id`. |
| `montecarlo_aws_collection_agent` | Registration of a Lambda-backed collection agent onto an AWS deployment. |
| `montecarlo_aws_collection_data_store` | Registration of an S3 bucket as a deployment's collection data store. |
| `montecarlo_azure_collection_agent` | Registration of a Function App-backed collection agent onto an Azure deployment. |
| `montecarlo_azure_collection_data_store` | Registration of a blob container as a deployment's collection data store. |
| `montecarlo_gcp_collection_agent` | Registration of a Cloud Run-backed collection agent onto a GCP deployment. |
| `montecarlo_gcp_collection_data_store` | Registration of a GCS bucket as a deployment's collection data store. |
| `montecarlo_generic_collection_agent` | Registration of a self-hosted collection agent onto a generic deployment. |
| `montecarlo_generic_collection_agent_oauth_client` | An OAuth client a generic collection agent presents. The secret is returned once, on create. |
| `montecarlo_generic_collection_agent_token` | A token a generic collection agent presents. The secret is returned once, on create. |

The integrations that run through a deployment. A warehouse or a BI container holds
connections; a connection joins one of them to the credentials it reads with, and takes its
type from them:

| Resource | Manages |
|----------|---------|
| `montecarlo_warehouse` | A warehouse: the container its connections belong to, and the deployment they run through. |
| `montecarlo_connection` | A connection on a warehouse or BI container, reading with a given set of credentials. |
| `montecarlo_bi_container` | A BI container: the container connections to a BI tool belong to, and the deployment they run through. |
| `montecarlo_etl_container` | An ETL container: one ETL or orchestration tool, such as Fivetran or Airflow, and the deployment its connection runs through. |
| `montecarlo_snowflake_credentials` | Snowflake key pair credentials stored by Monte Carlo. |
| `montecarlo_bigquery_credentials` | BigQuery service account key credentials stored by Monte Carlo. |
| `montecarlo_redshift_credentials` | Redshift user and password credentials stored by Monte Carlo. |
| `montecarlo_databricks_metastore_sql_warehouse_credentials` | Databricks credentials stored by Monte Carlo, for a metadata connection. |
| `montecarlo_databricks_sql_warehouse_credentials` | Databricks credentials stored by Monte Carlo, for a query connection. |
| `montecarlo_azure_dedicated_sql_pool_credentials` | Azure Dedicated SQL Pool user and password credentials stored by Monte Carlo. |
| `montecarlo_azure_sql_database_credentials` | Azure SQL Database user and password credentials stored by Monte Carlo. |
| `montecarlo_clickhouse_credentials` | ClickHouse user and password credentials stored by Monte Carlo. |
| `montecarlo_db2_credentials` | Db2 user and password credentials stored by Monte Carlo. |
| `montecarlo_mariadb_credentials` | MariaDB user and password credentials stored by Monte Carlo. |
| `montecarlo_mysql_credentials` | MySQL user and password credentials stored by Monte Carlo. |
| `montecarlo_oracle_credentials` | Oracle user and password credentials stored by Monte Carlo. |
| `montecarlo_postgres_credentials` | PostgreSQL user and password credentials stored by Monte Carlo. |
| `montecarlo_sap_hana_credentials` | SAP HANA user and password credentials stored by Monte Carlo. |
| `montecarlo_starburst_enterprise_credentials` | Starburst Enterprise user and password credentials stored by Monte Carlo. |
| `montecarlo_starburst_galaxy_credentials` | Starburst Galaxy user and password credentials stored by Monte Carlo. |
| `montecarlo_teradata_credentials` | Teradata user and password credentials stored by Monte Carlo. |
| `montecarlo_looker_credentials` | Looker API key credentials stored by Monte Carlo. |
| `montecarlo_looker_git_clone_credentials` | An HTTPS token or SSH key stored by Monte Carlo, to clone the LookML repository behind a Looker instance. |
| `montecarlo_power_bi_credentials` | Power BI credentials stored by Monte Carlo: an Entra ID app, signing in as itself or as a user. |
| `montecarlo_tableau_credentials` | Tableau credentials stored by Monte Carlo: a password, a personal access token or a connected app. |
| `montecarlo_airflow_credentials` | Airflow credentials stored by Monte Carlo: the host name of the Airflow instance. |
| `montecarlo_azure_data_factory_credentials` | Azure Data Factory credentials stored by Monte Carlo: an Entra ID app and the factory it reads. |
| `montecarlo_fivetran_credentials` | Fivetran API key credentials stored by Monte Carlo. |
| `montecarlo_gcp_dataform_credentials` | Dataform service account key credentials stored by Monte Carlo. |
| `montecarlo_informatica_v2_credentials` | Informatica credentials stored by Monte Carlo: a username and password, or OAuth. |
| `montecarlo_mulesoft_credentials` | MuleSoft Anypoint connected app credentials stored by Monte Carlo. |
| `montecarlo_self_hosted_aws_credentials` | Credentials your agent reads from AWS Secrets Manager. Monte Carlo stores only where to find them. |
| `montecarlo_self_hosted_azure_credentials` | The same, from Azure Key Vault. |
| `montecarlo_self_hosted_gcp_credentials` | The same, from GCP Secret Manager. |
| `montecarlo_self_hosted_env_var_credentials` | The same, from an environment variable on the agent. |
| `montecarlo_self_hosted_file_credentials` | The same, from a file mounted into the agent. |

A self-hosted credentials resource records a reference, not a secret. The secret itself has to
exist in your store already, holding the JSON schema documented for its connection type, and
the agent has to be able to read it. See
[self-hosted credentials](https://docs.getmontecarlo.com/docs/self-hosted-credentials) for both.

The tools alerts are sent to. Each integration resource connects one tool, with its secret in
write-only arguments. Destroying one deletes the integration, and is refused while a notification
channel still sends to it. Slack is connected in the Monte Carlo app, because installing the
Slack app needs a browser; its settings resource then sets how alerts behave in one workspace:

| Resource | Manages |
|----------|---------|
| `montecarlo_azure_devops_notification_integration` | An Azure DevOps organization alerts create work items in. |
| `montecarlo_datadog_notification_integration` | A Datadog site alerts create incidents on. |
| `montecarlo_jira_notification_integration` | A Jira site alerts create tickets on. |
| `montecarlo_opsgenie_notification_integration` | An Opsgenie account alerts create Opsgenie alerts in. |
| `montecarlo_pagerduty_notification_integration` | A PagerDuty service or Event Orchestration alerts create incidents on. |
| `montecarlo_servicenow_notification_integration` | A ServiceNow instance alerts create incidents on. |
| `montecarlo_slack_notification_settings` | How alerts behave in a Slack workspace. Destroying it restores the defaults. |
| `montecarlo_webex_notification_integration` | A Webex bot that posts alerts to Webex spaces. |

Data sources read something already registered. Each is looked up by its own id attribute —
not by `id`, which is computed:

| Data source | Lookup argument |
|-------------|-----------------|
| `montecarlo_aws_collection_agent` | `collection_agent_id` |
| `montecarlo_aws_collection_data_store` | `collection_data_store_id` |
| `montecarlo_azure_collection_agent` | `collection_agent_id` |
| `montecarlo_azure_collection_data_store` | `collection_data_store_id` |
| `montecarlo_gcp_collection_agent` | `collection_agent_id` |
| `montecarlo_gcp_collection_data_store` | `collection_data_store_id` |
| `montecarlo_generic_collection_agent` | `collection_agent_id` |
| `montecarlo_generic_collection_agent_oauth_client` | `credential_id` |
| `montecarlo_generic_collection_agent_token` | `credential_id` |
| `montecarlo_warehouse` | `warehouse_id` |
| `montecarlo_connection` | `connection_id` |
| `montecarlo_bi_container` | `bi_container_id` |
| `montecarlo_etl_container` | `etl_container_id` |
| `montecarlo_snowflake_credentials` | `credentials_id` |
| `montecarlo_bigquery_credentials` | `credentials_id` |
| `montecarlo_redshift_credentials` | `credentials_id` |
| `montecarlo_databricks_metastore_sql_warehouse_credentials` | `credentials_id` |
| `montecarlo_databricks_sql_warehouse_credentials` | `credentials_id` |
| `montecarlo_azure_dedicated_sql_pool_credentials` | `credentials_id` |
| `montecarlo_azure_sql_database_credentials` | `credentials_id` |
| `montecarlo_clickhouse_credentials` | `credentials_id` |
| `montecarlo_db2_credentials` | `credentials_id` |
| `montecarlo_mariadb_credentials` | `credentials_id` |
| `montecarlo_mysql_credentials` | `credentials_id` |
| `montecarlo_oracle_credentials` | `credentials_id` |
| `montecarlo_postgres_credentials` | `credentials_id` |
| `montecarlo_sap_hana_credentials` | `credentials_id` |
| `montecarlo_starburst_enterprise_credentials` | `credentials_id` |
| `montecarlo_starburst_galaxy_credentials` | `credentials_id` |
| `montecarlo_teradata_credentials` | `credentials_id` |
| `montecarlo_looker_credentials` | `credentials_id` |
| `montecarlo_looker_git_clone_credentials` | `credentials_id` |
| `montecarlo_power_bi_credentials` | `credentials_id` |
| `montecarlo_tableau_credentials` | `credentials_id` |
| `montecarlo_airflow_credentials` | `credentials_id` |
| `montecarlo_azure_data_factory_credentials` | `credentials_id` |
| `montecarlo_fivetran_credentials` | `credentials_id` |
| `montecarlo_gcp_dataform_credentials` | `credentials_id` |
| `montecarlo_informatica_v2_credentials` | `credentials_id` |
| `montecarlo_mulesoft_credentials` | `credentials_id` |
| `montecarlo_self_hosted_aws_credentials` | `credentials_id` |
| `montecarlo_self_hosted_azure_credentials` | `credentials_id` |
| `montecarlo_self_hosted_gcp_credentials` | `credentials_id` |
| `montecarlo_self_hosted_env_var_credentials` | `credentials_id` |
| `montecarlo_self_hosted_file_credentials` | `credentials_id` |
| `montecarlo_azure_devops_notification_integration` | `integration_id` |
| `montecarlo_datadog_notification_integration` | `integration_id` |
| `montecarlo_jira_notification_integration` | `integration_id` |
| `montecarlo_opsgenie_notification_integration` | `integration_id` |
| `montecarlo_pagerduty_notification_integration` | `integration_id` |
| `montecarlo_servicenow_notification_integration` | `integration_id` |
| `montecarlo_webex_notification_integration` | `integration_id` |
| `montecarlo_slack_notification_integration` | `team_id`, or `enterprise_id` for an Enterprise Grid install |

`terraform providers schema -json` lists every attribute of every resource and data source
above, with its description.

## Import

Every resource supports import, keyed on the `id` Monte Carlo assigned — the same id the API
and the corresponding data source return. This is the path for a deployment or agent that was
registered by hand before the provider existed:

```bash
terraform import montecarlo_deployment.agent <deployment-id>
```

Import brings the resource under management without recreating it. Run `terraform plan`
afterwards: an empty plan means the configuration matches what is registered.

Secrets are the exception. Monte Carlo never returns them, so an import brings in none, and a
resource that takes one plans an in-place update to set each `<name>_wo_version`. Applying it
sends the secrets in the configuration. An empty plan therefore says nothing about whether a
secret matches what Monte Carlo holds.

## Secrets

Every secret you give the provider is a write-only argument, named `<name>_wo`: Terraform sends
it to Monte Carlo on apply and never stores it in state or in a plan file. For example
`private_key_wo` on `montecarlo_snowflake_credentials`, or `client_secret_wo` inside a
`service_principal` block.

Terraform cannot see a change to a value it never stored, so each one has a
`<name>_wo_version` beside it, required whenever the secret is set. Changing only the secret
plans nothing. To send a new value, change it and bump the version together:

```hcl
private_key_wo         = file("${path.module}/snowflake_key.p8")
private_key_wo_version = 2 # was 1
```

A secret that comes from another resource, such as a generated key, does not trigger an update
when that resource replaces it; bump the version in the same change. That other resource usually
still holds the secret in its own state.

The secrets Monte Carlo generates are different. `mcd_token` on
`montecarlo_generic_collection_agent_token` and `client_secret` on
`montecarlo_generic_collection_agent_oauth_client` are returned once, when created, so the
resource holds them in state, and anyone who can read the state can read them. Keep state in a
backend that encrypts it and limits who can read it. To pass one on, use a write-only argument,
such as `aws_secretsmanager_secret_version.secret_string_wo`, so it is not stored twice; a
`sensitive` output is stored in state too. The
[token](examples/resources/montecarlo_generic_collection_agent_token) and
[OAuth client](examples/resources/montecarlo_generic_collection_agent_oauth_client) examples
show how.

## Credentials

Credentials can be set on the provider, taken from the environment, or read from a profile
written by the [Monte Carlo CLI](https://docs.getmontecarlo.com/docs/using-the-cli), in that
order. If you have run the CLI, the provider works with nothing configured at all. The
endpoint defaults to `https://api.getmontecarlo.com`, which serves every instance:

```hcl
provider "montecarlo" {}
```

The profile is a section of `~/.mcd/profiles.ini`, shared with the CLI and the Python SDK, so
credentials are configured once per machine. The provider reads `MCD_DEFAULT_PROFILE`, then
`default`; it does not follow the profile the CLI's `profile use` selects.

| Provider attribute | Environment variable | Profile key |
|--------------------|----------------------|-------------|
| `endpoint` | — | `mcd_api_endpoint` |
| `token_id` | `MCD_DEFAULT_API_ID` | `mcd_id` |
| `token_secret` | `MCD_DEFAULT_API_TOKEN` | `mcd_token` |
| `client_id` | `MCD_DEFAULT_OAUTH_CLIENT_ID` | `mcd_oauth_client_id` |
| `client_secret` | `MCD_DEFAULT_OAUTH_CLIENT_SECRET` | `mcd_oauth_client_secret` |
| `instance` | `MCD_DEFAULT_INSTANCE_ID` | `mcd_instance_id` |
| `token` | — | — |
| `token_url` | — | `mcd_token_endpoint` |
| `profile` | `MCD_DEFAULT_PROFILE` | — |

`token_id`/`token_secret` are an API token pair, and `client_id`/`client_secret` are OAuth
client credentials, which also need `instance`. `token` is a bearer token obtained elsewhere,
set only on the provider. Set one mechanism, not several. See
[API authentication](https://docs.getmontecarlo.com/docs/api-authentication) for how to obtain
either.

If you do put credentials in your configuration, keep them in variables and the values in a
`*.tfvars` file — never a literal in a committed `.tf` file.

## Examples

- [`examples/provider/`](examples/provider) — the provider block, and the credential alternatives.
- [`examples/resources/`](examples/resources) — one directory per resource, each a complete
  configuration: the deployment, the cloud resources where the platform has any, and the
  registration. The collection agents on AWS, Azure and GCP use the published agent modules;
  the data stores define their bucket and role inline; the generic agent mints the credential
  the agent presents (a [token](examples/resources/montecarlo_generic_collection_agent_token) or
  an [OAuth client](examples/resources/montecarlo_generic_collection_agent_oauth_client)) and
  registers the agent you run with it.
- [`examples/guides/`](examples/guides) — the snippets only the registry guides embed.

The guides: [Connect a Snowflake warehouse](docs/guides/connect-a-snowflake-warehouse.md),
[Deploy a collection agent](docs/guides/deploy-a-collection-agent.md),
[Use self-hosted credentials](docs/guides/use-self-hosted-credentials.md) and
[Authenticate the provider](docs/guides/authenticate-the-provider.md).

For an integration, [`montecarlo_connection`](examples/resources/montecarlo_connection) is the
one to read first: it carries the whole chain, from the deployment through to the connection.
The others narrow it — [`montecarlo_warehouse`](examples/resources/montecarlo_warehouse) stops
at the warehouse, and the two credentials examples cover the alternatives for where the secret
lives, Monte Carlo managed
([`montecarlo_snowflake_credentials`](examples/resources/montecarlo_snowflake_credentials)) or
your own store
([`montecarlo_self_hosted_aws_credentials`](examples/resources/montecarlo_self_hosted_aws_credentials)).
The self-hosted credentials resources differ only in where the secret is read from, so the AWS
one reads across to the others. Databricks takes a metadata and a query connection on the same
warehouse, so one example covers both of its credentials resources
([`montecarlo_databricks_metastore_sql_warehouse_credentials`](examples/resources/montecarlo_databricks_metastore_sql_warehouse_credentials)).
Each notification integration has its own example, with the secret taken from an ephemeral
variable. [`montecarlo_slack_notification_settings`](examples/resources/montecarlo_slack_notification_settings)
finds the workspace with its data source first.
A resource with no directory here has no example yet.
