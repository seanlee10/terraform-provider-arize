# Terraform Provider for Arize

[![GitHub release](https://img.shields.io/github/v/release/seanlee10/terraform-provider-arize?style=flat-square)](https://github.com/seanlee10/terraform-provider-arize/releases)

Manage your Arize account infrastructure as code with Terraform. Create and manage users, organizations, spaces, custom roles, evaluators, datasets, SAML/SSO configuration, and team access with full GitOps support.

## Features

✅ **User Management** - Create users, query existing users, manage access  
✅ **Organizations** - Create organizations and set members' organization roles  
✅ **Space Management** - Create and manage ML model monitoring spaces  
✅ **Team Access Control** - Assign users to spaces with role-based permissions  
✅ **Custom Roles** - Define custom roles and their permissions  
✅ **SAML/SSO** - Configure SAML identity providers and role mappings for enterprise SSO  
✅ **Evaluators** - Version LLM-as-judge and Python code evaluators alongside your app  
✅ **Datasets** - Keep dataset examples in a CSV and sync them to Arize on every apply  
✅ **Multi-Environment** - Deploy to dev, staging, and production with safety checks  
✅ **Import Existing** - Adopt Terraform for existing Arize infrastructure  
✅ **Data Sources** - Query and reference existing resources in your config  

## Quick Start

### 1. Get Your API Key

Generate an API key in your Arize account settings.

### 2. Configure Terraform

```hcl
terraform {
  required_providers {
    arize = {
      source  = "seanlee10/arize"
      version = "~> 0.3.6"
    }
  }
}

provider "arize" {
  # API key from ARIZE_API_KEY environment variable
  # or set explicitly:
  # api_key = var.arize_api_key

  # EU accounts (see "EU Accounts" below):
  # endpoint = "https://app.eu-west-1a.arize.com/graphql"
}

# Look up an existing user. Arize can add users to spaces only after they
# accept their invitation, so add people who already have an account.
data "arize_users" "all" {}

locals {
  user_ids = {
    for user in data.arize_users.all.users : lower(user.email) => user.id
    if user.status == "active"
  }
}

# Create a space
resource "arize_space" "ml_models" {
  name    = "ml-models"
  private = false

  # Optional: defaults to the account's first organization. Set
  # organization_name (as shown in Arize) or organization_id (the segment
  # after /organizations/ in the Arize UI URL, or from `ax organizations list`).
  # organization_name = "Experimentation"
}

# Add the user to the space
resource "arize_space_member" "alice_access" {
  space_id = arize_space.ml_models.id
  user_id  = lookup(local.user_ids, "alice@company.com", null)
  role     = "member"

  lifecycle {
    precondition {
      condition     = contains(keys(local.user_ids), "alice@company.com")
      error_message = "alice@company.com isn't an active Arize user yet."
    }
  }
}
```

### 3. Deploy

```bash
export ARIZE_API_KEY="your-api-key-here"
terraform init
terraform plan
terraform apply
```

## Resources

| Resource | Description |
|----------|-------------|
| `arize_user` | Invite and manage users in your Arize account |
| `arize_role` | Manage custom roles and their permissions |
| `arize_organization` | Create and manage organizations |
| `arize_organization_member` | Set a user's organization role |
| `arize_space` | Create and manage ML monitoring spaces |
| `arize_space_member` | Add users to spaces with role-based access |
| `arize_saml_idp` | Configure SAML identity provider for enterprise SSO |
| `arize_evaluator` | Manage LLM-as-judge (`template`) and Python (`code`) evaluators |
| `arize_dataset` | Manage a dataset and its examples, synced from a CSV or any list of rows |

## Data Sources

| Data Source | Description |
|-------------|-------------|
| `arize_users` | Query all users in your account |
| `arize_roles` | Query all predefined and custom roles (including ones created in UI) |
| `arize_organizations` | List the organizations the API key can access (including ones created in UI) |
| `arize_evaluators` | List evaluators in a space (including ones created in UI) |

API keys aren't managed by this provider yet; use the Arize UI or `ax api-keys`.

## Users

Creating an `arize_user` sends an email invitation with the Member account role. Until it's accepted, the user has status `invited` and can't be added to spaces: an `arize_space_member` for it fails with "User hasn't accepted the invitation yet", so run `terraform apply` again after they accept. After acceptance, the next plan picks up the user's new ID and the name they entered at signup. [Example 2](examples/02_team_management/) invites a team and adds members to spaces only once they're active.

**Destroying an `arize_user` deactivates the user in Arize**, removing their access. Destroying one that is still invited cancels the invitation.

Arize can't change a user's email, so **changing `email` replaces the user**: the old user is deactivated and the new email gets an invitation. Changes in letter case only are ignored.

## Organizations

`arize_organization` creates an organization (this needs an account admin API key); spaces go in it with `organization_id = arize_organization.x.id`. **Destroying an `arize_organization` deletes everything in it**: its spaces and their projects, datasets, evaluators, and monitors, and its integrations, SAML IdPs, and API keys. Protect it with `lifecycle { prevent_destroy = true }`.

`arize_organization_member` gives an existing user an organization role: `admin`, `member`, `readOnly`, or `annotator` (custom roles aren't supported for organizations by the Arize API; the `annotator` rule is the same as for spaces). Destroying it removes the user from the organization **and, per Arize's API docs, all its spaces**. Adding a user to a space with `arize_space_member` already adds them to the organization, so you need `arize_organization_member` only to choose the organization role or to add users without a space. Account admins can see every organization, so Arize doesn't report a role set for them and the configured one is kept. [Example 10](examples/10_organizations/) creates a team's organization, members, and spaces.

## Space Roles

When adding users to spaces, choose from:

- **`admin`** - Can manage space settings and add/remove members
- **`member`** - Can view all content and edit models
- **`readOnly`** - Can view content but cannot edit
- **`annotator`** - Can provide annotations and feedback

`role` must be one of these (case-sensitive). Removing an `arize_space_member` removes the user from the space. The `annotator` role follows the user's account role: users with the Annotator account role can only be annotators in spaces, and other users can't be annotators.

## SAML/SSO Configuration

Configure enterprise Single Sign-On (SSO) using SAML:

```hcl
resource "arize_saml_idp" "company_saml" {
  # SAML metadata URL from your identity provider
  metadata_url = "https://idp.company.com/metadata.xml"

  # Email domains allowed for this SAML IdP
  email_domains_list = ["company.com"]

  # Enforce SAML login (optional)
  enforce_saml = false

  # Re-apply role mappings on every login
  sync_user_roles = true

  # Map IdP groups (SAML attributes) to Arize roles
  role_mappings = [
    {
      attributes  = { groups = "ml-team" }
      org_id      = var.org_id
      org_role    = "member"
      space_roles = { (arize_space.ml_models.id) = "admin" }
    },
    {
      attributes       = { groups = "arize-admins" }
      is_account_admin = true
    },
  ]
}
```

Org and space roles in `role_mappings` and the `default_*` settings are built-in names: `admin`, `member`, `readOnly`, `annotator`. Users who match no mapping are rejected unless `allow_login_with_defaults = true`, which requires all four of `default_org_id`, `default_org_role_id`, `default_space_id`, and `default_space_role_id`.

**Limitations:**
- The Arize API cannot delete a SAML IdP. `terraform destroy` removes it from state only (with a warning); delete it in the Arize UI.
- Each apply sends the whole IdP configuration, so changes made in the Arize UI are overwritten.

**Benefits:**
- Centralized identity management (Okta, Azure AD, Google Workspace, etc.)
- Automatic user provisioning on first SAML login
- Role-based access control managed by Terraform
- Single source of truth for team structure

See [SAML SSO example](examples/06_saml_sso_setup/) for complete setup.

## Working with Custom Roles

Define custom roles and their permissions in Terraform:

```hcl
resource "arize_role" "data_scientist" {
  name        = "data-scientist"
  description = "Project, dataset, and experiment access"
  permissions = [
    "PROJECT_READ",
    "DATASET_READ",
    "DATASET_CREATE",
    "EXPERIMENT_READ",
    "EXPERIMENT_CREATE",
  ]
}

# Grant the custom role in a space to an IdP group
resource "arize_saml_idp" "sso" {
  metadata_url       = "https://idp.company.com/metadata.xml"
  email_domains_list = ["company.com"]

  role_mappings = [{
    attributes         = { groups = "data-science" }
    org_id             = var.org_id
    org_role           = "member"
    space_custom_roles = { (arize_space.ml_models.id) = arize_role.data_scientist.id }
  }]
}
```

Permissions are identifiers such as `PROJECT_READ`, `DATASET_CREATE`, or `MONITOR_UPDATE`; the API rejects unknown values. Predefined roles (Account Admin, Space Member, and so on) can't be managed, only looked up.

Custom roles apply per space (`space_custom_roles`) or per project (`project_roles`). Arize rejects them as `org_role` or as a `default_*_role_id`.

To reference roles created in the Arize UI, or predefined roles, use the data source:

```hcl
# Query all roles (predefined and custom)
data "arize_roles" "all" {}

# Create a map for easy reference
locals {
  roles = { for role in data.arize_roles.all.roles : role.name => role.id }
}

# Reference a UI-created role by name
resource "arize_saml_idp" "sso" {
  metadata_url       = "https://idp.company.com/metadata.xml"
  email_domains_list = ["company.com"]

  role_mappings = [{
    attributes         = { groups = "data-science" }
    org_id             = var.org_id
    org_role           = "member"
    space_custom_roles = { (arize_space.ml_models.id) = local.roles["data-scientist"] }
  }]
}
```

Each role in `data.arize_roles.all.roles` has `id`, `name`, `description`, `permissions`, and `is_predefined`.

See [SAML with Custom Roles](examples/07_saml_custom_roles/) and [Using Existing Roles](examples/08_using_existing_roles/) for more patterns.

## Evaluators

Manage LLM-as-judge and Python code evaluators as code:

```hcl
resource "arize_evaluator" "correctness" {
  space_id       = arize_space.ml_models.id
  name           = "answer-correctness"
  commit_message = "Initial correctness judge"

  template = {
    column_name = "correctness"
    template    = <<-EOT
      Question: {input}
      Answer: {output}
      Is the answer correct? Respond with "correct" or "incorrect".
    EOT
    classification_choices = { correct = 1, incorrect = 0 }
    direction              = "maximize"

    # Optional: omit the whole llm block to use the space's default LLM
    # integration. Set integration_name (as shown in Arize under
    # Settings -> AI Providers) or integration_id (`ax ai-integrations list`).
    llm = {
      integration_name = "OpenAI"
      model_name       = "gpt-4o"
    }
  }
}

resource "arize_evaluator" "non_empty" {
  space_id = arize_space.ml_models.id
  name     = "non-empty-output"

  code = {
    column_name = "non_empty_output"
    class_name  = "NonEmptyOutput"
    imports     = file("${path.module}/evals/imports.py")
    code        = file("${path.module}/evals/non_empty.py")
  }
}
```

**How changes apply:**
- Changing `template` or `code` publishes a new evaluator version (`version_number` increments) using `commit_message`
- `name` and `description` are edited in place without a new version
- Changing `space_id` or `data_granularity` (`span`, `trace`, `session`), or switching between `template` and `code`, replaces the evaluator

**Limitations:**
- The Arize API cannot clear a description, so removing `description` keeps the current one (Terraform shows a warning)
- Arize normalizes `llm.invocation_parameters` / `provider_parameters` per provider, so edits made outside Terraform aren't detected
- Harness, remote, and System One evaluator types aren't supported yet

See [Evaluators example](examples/09_evaluators/) for both evaluator types and the data source.

## Datasets

Keep a dataset's examples in a file and let Terraform keep Arize in sync:

```hcl
resource "arize_dataset" "basic_quiz" {
  space_id   = arize_space.ml_models.id
  name       = "basic-quiz"
  key_column = "question"
  examples   = { for row in csvdecode(file("${path.module}/datasets/basic_quiz.csv")) : row.question => row }
}
```

```csv
question,answer
What is the capital of France?,Paris
How many days are in a leap year?,366
```

`examples` is a map from each row's `key_column` value to the row. Each row is a map of column to string value and must include the key column with the same value as its map key. The `for` expression above builds it from a CSV; use `jsondecode` the same way for JSON.

**How changes apply:**
- Rows are matched to existing examples by `key_column`, and every apply edits the dataset's latest version in place (no new version):
  - a row whose other columns changed is updated, and a column removed from a row is cleared
  - a new key adds an example
  - a key no longer in `examples` deletes its example
- `terraform plan` shows changes per key, e.g. `~ "What is the capital of France?" = { ~ "answer" = "Lyon" -> "Paris" }`
- Changing a row's key counts as deleting that example and adding a new one
- Renaming the dataset (`name`) is done in place; changing `space_id` replaces the dataset

**Limitations:**
- Every key must be unique: duplicate keys in the file fail with Terraform's duplicate key error, and duplicate keys added in the Arize UI make plan fail until removed
- Column values are strings; `id`, `created_at`, `updated_at`, and `annotations` are reserved column names
- Dataset versions aren't managed: changes always apply to the latest version

## Import Existing Resources

Adopt Terraform for your existing Arize infrastructure:

```bash
# Import a user
terraform import arize_user.alice "<user_id or pending invitation_id>"

# Import a space
terraform import arize_space.prod "<space_id>"

# Import an organization
terraform import arize_organization.team "<organization_id>"

# Import an organization membership (organization ID : user ID)
terraform import arize_organization_member.alice "<organization_id>:<user_id>"

# Import a space membership (space ID : user ID)
terraform import arize_space_member.alice_access "<space_id>:<user_id>"

# Import a custom role
terraform import arize_role.data_scientist "<role_id>"

# Import an evaluator (space ID / evaluator ID)
terraform import arize_evaluator.correctness "<space_id>/<evaluator_id>"

# Import a dataset (dataset ID : key column)
terraform import arize_dataset.basic_quiz "<dataset_id>:question"

# Import a SAML IdP
terraform import arize_saml_idp.company_saml "<idp_id>"
```

Then create matching Terraform configuration for the imported resource.

## Documentation & Examples

### 📖 Guides
- **[Comprehensive Guide](docs/GUIDE.md)** - Complete guide covering all use cases, advanced patterns, and best practices
- **[Architecture Guide](CLAUDE.md)** - Technical architecture, development workflow, and code patterns

### 📝 Examples
Browse practical, ready-to-use examples in the [examples/](examples/) directory. Each is a self-contained configuration in its own directory:

1. **[Basic Setup](examples/01_basic_setup/)** - A space and an existing user added to it
2. **[Team Management](examples/02_team_management/)** - Invite a team and give members space roles
3. **[Datasets from CI](examples/03_datasets/)** - Sync a dataset from a CSV file on every apply
4. **[Multi-Environment](examples/04_multi_environment/)** - Dev/staging/prod with a production safety check
5. **[Importing Resources](examples/05_importing_existing_resources/)** - Migrate existing infrastructure to Terraform
6. **[SAML/SSO Setup](examples/06_saml_sso_setup/)** - Enterprise SSO with role mapping and team provisioning
7. **[SAML with Custom Roles](examples/07_saml_custom_roles/)** - Fine-grained permission control with custom roles
8. **[Using Existing Roles](examples/08_using_existing_roles/)** - Query and reference roles created in Arize UI
9. **[Evaluators](examples/09_evaluators/)** - LLM-as-judge and code evaluators with versioning
10. **[Organizations](examples/10_organizations/)** - A team's organization, organization roles, and spaces

See [examples/README.md](examples/README.md) for a detailed guide to each example.

## Building & Development

### Build the Provider

```bash
make build
```

This creates the provider binary at `bin/terraform-provider-arize`.

### Installation (Local Development)

```bash
make install
```

Installs the provider binary to your local Terraform plugin directory for testing, as `seanlee10/arize` at the latest release tag (override with `make install VERSION=x.y.z`) for your Terraform's platform. Then run `terraform init -upgrade` in your project.

### Testing

```bash
# Run unit tests
make test

# Run acceptance tests (requires ARIZE_API_KEY environment variable)
make testacc

# Format code
make fmt
```

### Development Setup

See [CLAUDE.md](CLAUDE.md) for:
- Architecture overview
- Development workflow
- Debugging tips
- Known limitations and TODOs

## Common Workflows

### Onboard a New Team Member

1. Add an `arize_user` and `terraform apply`: Arize emails an invitation.
2. After they accept, add their `arize_space_member` resources (or let them be added automatically, as in [example 2](examples/02_team_management/)) and `terraform apply` again.

### Create Multiple Environments

Use the [multi-environment example](examples/04_multi_environment/), with one state per environment:

```bash
terraform apply -var="environment=dev"
terraform apply -var="environment=staging"
terraform apply -var="environment=prod" -var="enable_production=true"
```

## Configuration Reference

### Provider Configuration

```hcl
provider "arize" {
  # API key for authentication (surrounding whitespace is trimmed)
  # Optional: defaults to the ARIZE_API_KEY environment variable
  api_key = var.arize_api_key

  # GraphQL endpoint
  # Optional: defaults to https://app.arize.com/graphql
  endpoint = "https://app.arize.com/graphql"

  # REST API base URL, used for users, roles, datasets, space updates and
  # deletes, and integration names
  # Optional: defaults to the REST API of the endpoint's cluster
  rest_endpoint = "https://api.arize.com"
}
```

| Argument | Default | Used for |
|----------|---------|----------|
| `api_key` | `ARIZE_API_KEY` environment variable | Authentication (sensitive; surrounding whitespace is trimmed) |
| `endpoint` | `https://app.arize.com/graphql` | GraphQL API: spaces, space members, SAML IdPs, evaluators, user types |
| `rest_endpoint` | The REST API of `endpoint`'s cluster: `app.<region>.arize.com/graphql` → `https://api.<region>.arize.com`; otherwise `https://api.arize.com` | REST API: users, roles, datasets, space updates and deletes, integration names |

### EU Accounts

API keys work only on their own cluster. EU accounts set only the EU endpoint; `rest_endpoint` follows it:

```hcl
provider "arize" {
  endpoint = "https://app.eu-west-1a.arize.com/graphql"
  # rest_endpoint defaults to https://api.eu-west-1a.arize.com
}
```

### Environment Variables

- `ARIZE_API_KEY` - Your Arize API key for authentication

## Requirements

- Terraform >= 1.0
- Go >= 1.21 (for building from source)
- Valid Arize account with API key

## Support

For questions, issues, or contributions, visit the [GitHub repository](https://github.com/seanlee10/terraform-provider-arize).

## License

This Terraform provider is open source and available under the [MIT License](LICENSE).

## Changelog

See [releases](https://github.com/seanlee10/terraform-provider-arize/releases) for version history and updates.
