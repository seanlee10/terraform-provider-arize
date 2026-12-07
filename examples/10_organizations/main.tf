# Example 10: Organizations - A Team's Organization, Members, and Spaces
#
# Creates an organization for a team, gives existing users an organization
# role, and creates the team's spaces in it. Creating an organization needs an
# account admin API key.
#
#   terraform apply -var='admins=["alice@company.com"]' -var='members=["bob@company.com"]'
#
# Destroying an arize_organization deletes everything in it (spaces,
# projects, datasets, evaluators, integrations, ...), so it is protected with
# prevent_destroy below.

terraform {
  required_providers {
    arize = {
      source  = "seanlee10/arize"
      version = ">= 0.4.0"
    }
  }
}

provider "arize" {
  # API key loaded from the ARIZE_API_KEY environment variable
}

variable "team" {
  description = "Team name, used for the organization and its spaces."
  type        = string
  default     = "Agent Engineering"
}

variable "admins" {
  description = "Emails of existing users to make organization admins."
  type        = list(string)
  default     = []
}

variable "members" {
  description = "Emails of existing users to make organization members."
  type        = list(string)
  default     = []
}

resource "arize_organization" "team" {
  name        = var.team
  description = "Organization for the ${var.team} team"

  lifecycle {
    prevent_destroy = true
  }
}

# Organization roles go to users who have already accepted their invitation
# (Arize can't add pending invitations to organizations).
data "arize_users" "all" {}

locals {
  user_ids = { for u in data.arize_users.all.users : lower(u.email) => u.id if u.status == "active" }
  roles = merge(
    { for e in var.members : lower(e) => "member" },
    { for e in var.admins : lower(e) => "admin" },
  )
}

resource "arize_organization_member" "team" {
  for_each = local.roles

  organization_id = arize_organization.team.id
  user_id         = lookup(local.user_ids, each.key, null)
  role            = each.value

  lifecycle {
    precondition {
      condition     = contains(keys(local.user_ids), each.key)
      error_message = "No active Arize user has the email ${each.key}. Invite them with arize_user and apply again after they accept."
    }
  }
}

resource "arize_space" "spaces" {
  for_each = toset(["dev", "prod"])

  name            = "${var.team} ${each.key}"
  description     = "${each.key} space for the ${var.team} team"
  private         = false
  organization_id = arize_organization.team.id
}

# All organizations the API key can see, including ones created in the UI.
data "arize_organizations" "all" {}

output "organization_id" {
  value = arize_organization.team.id
}

output "space_ids" {
  value = { for k, s in arize_space.spaces : k => s.id }
}

output "all_organizations" {
  value = { for o in data.arize_organizations.all.organizations : o.name => o.id }
}
