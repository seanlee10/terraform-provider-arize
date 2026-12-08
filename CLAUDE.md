# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

This is a Terraform provider for Arize, enabling Infrastructure as Code management of Arize resources (users, custom roles, organizations, organization memberships, spaces, space memberships, SAML IdPs, evaluators, and datasets). It uses the Terraform Plugin Framework (Go-based) and communicates with Arize's GraphQL API, plus the REST API for custom roles, users, organizations, and datasets.

## Architecture

### High-Level Design

```
User Terraform Config (.tf files)
         ↓
Terraform Plugin Framework
         ↓
Provider (provider.go)
  ├── Resources (9 total)
  ├── Data Sources (4 total)
  └── Configuration (API key, endpoint)
         ↓
GraphQL Client (internal/client/)
  ├── Authentication (x-api-key header)
  ├── Queries (read operations)
  └── Mutations (create/update/delete)
         ↓
Arize GraphQL API (app.arize.com/graphql)
```

### Core Components

**Provider & Resources** (`internal/provider/`)
- `provider.go` - Main provider configuration, registers resources and data sources
- `resource_*.go` - CRUD operations for: user, role, organization, organization_member, space, space_member, saml_idp, evaluator, dataset
- `data_source_*.go` - Read-only data sources for: users, roles, organizations, evaluators

**GraphQL Client** (`internal/client/`)
- `graphql.go` - HTTP client with x-api-key authentication
- `queries.go` - GraphQL read operations (GetUser, ListUsers, etc.)
- `mutations.go` - GraphQL write operations (CreateSpace, AssignSpaceMembership, etc.)
- `models.go` - Data structures for users
- `users_rest.go` - REST user CRUD (the GraphQL user mutations no longer exist)
- `organizations.go` - REST organization CRUD and membership, GraphQL member reads
- `rest.go`, `roles.go`, `spaces.go` - REST client (Bearer auth), custom role CRUD, and space deletion (the GraphQL `deleteSpace` mutation returns an internal server error)
- `models_space.go` - Data structures for spaces and space members

### Critical API Knowledge

**Authentication Header**
The GraphQL API uses the `x-api-key` header, NOT `Authorization: Bearer`. This is different from many GraphQL APIs and is easy to get wrong. The REST API (`api.arize.com/v2`, `client/rest.go`) uses `Authorization: Bearer <same key>`.

A rejected or empty key gets HTTP 401 with a plain-text `Unauthorized` body (not JSON), so `execute()` checks the status before parsing. Any other status ≥ 400 without GraphQL `errors` is also an error: an empty result would read as "deleted" and drop the resource from state. Configure trims whitespace from the key (a trailing newline can't be sent in a header). Both clients time out after 2 minutes.

**Regions**
Keys only work on their own cluster; a valid key sent to another cluster gets 401 (401 errors say so). EU users set `endpoint = "https://app.eu-west-1a.arize.com/graphql"`; an unset `rest_endpoint` is derived from it (`app.<region>` → `https://api.<region>`, `restEndpointFor`), with a warning when the endpoint isn't in that form. Before v0.3.6 it always defaulted to the US REST API, so EU users without `rest_endpoint` could create spaces but not update or delete them.

**Query Patterns**
- **List resources**: Via `account.users`, `space.evaluators`, etc. (not root-level queries)
- **Get single resource**: Via `node(id)` query with GraphQL fragments (e.g., `... on User { ... }`)
- **Create/update**: Via mutations with `Input` types

**Example Query**
```graphql
query GetUser($id: ID!) {
  node(id: $id) {
    __typename
    ... on User {
      id
      email
      name
      status
      userType
      createdAt
    }
  }
}
```

### Users (`resource_user.go`, `client/users_rest.go`)

Verified against the live API:
- GraphQL has no `createUser`/`updateUser`/`deleteUser` mutations, and `node(id)` can't read invitations, so the resource uses REST `/v2/users` (GraphQL only for `user_type` on import).
- `POST /v2/users` creates an invitation (`AccountInvitation:` ID, status `INVITED`) and is idempotent on email: a pending invitation is returned as-is, an active member gets 409. The API stores the email as the invitation's name.
- Accepting creates a user with a new ID and the name entered at signup; the invitation ID then returns 404. Read falls back to `GET /v2/users?email=` (partial match, so compare exactly) and adopts the new ID.
- Invitations can't be added to spaces (GraphQL `assignSpaceMembership` rejects the ID, REST requires an existing user), so memberships work only after acceptance. `assignSpaceMembership` adds the organization membership itself.
- `DELETE /v2/users/{id}` on an active user deactivates it: REST then returns 404 and omits it from lists (so Read drops it from state), GraphQL `node(id)` shows `status: inactive`. On an invitation it cancels it. Either way a new invitation for the same email was accepted afterwards (not tested: a user who had signed up through an invitation). REST statuses are only `ACTIVE`, `INVITED`, `EXPIRED`.
- `invite_mode: NONE` creates an active user directly, without an invitation.
- REST status is uppercase; Read lowercases it to match values stored from GraphQL.
- `PATCH /v2/users/{id}` accepts only `name` (`email` is ignored like an unknown field), so an email change forces replacement. Arize stores emails lowercased; the replace check and Read compare case-insensitively.

### Spaces (`resource_space.go`)

- An account can have several organizations; `organization_id` or `organization_name` picks one (default: the first from `account.organizations`). Changing it replaces the space, unless the new value is the ID or name of the same organization (`organizationChanged`, `planOrganizationName`).
- An unset description reads back as `""`; Read keeps it null, otherwise every plan shows an update.
- Update uses REST `PATCH /v2/spaces/{id}` and always sends `name`, `description`, and `is_private`; a `null` description clears it (the API rejects `""`). Verified against the live API.
- `createSpace` returns only `Not Authorized` (`extensions.code: UNAUTHORIZED`) for any organization the key can't create spaces in, including a nonexistent one. Create then looks up `viewer.user` (email, `accountRole`) and each organization's `accountOrganizationUsers(search: email)` (partial match, so compare user IDs) and reports the user's role in every organization (`space_create_error.go`). Account admins are listed as `ACCOUNT_ADMIN` with no role.
- Import takes the space ID; `organization_id` is stored as the organization's ID.
- A `""` description is sent as `null` on update (the API rejects `""`); `organization_id`/`organization_name` reject `""`.
- GraphQL `account.organizations` and REST `/v2/organizations` return organizations in different orders, so "the first organization" isn't stable across APIs.
- Who can create spaces (from the Arize source, `isAccountOrgMember` / `hasHybridOrgMemberAccess`): account admins in any organization of their account, and users with the `admin` or `member` organization role (legacy role or predefined role binding); read-only users can't. An organization from another account is always refused.

### IDs and Names (`name_resolution.go`, `client/globalid.go`, `client/lookup.go`)

- Arize IDs are Relay global IDs: base64 of `Type:number:suffix` (e.g. `LlmIntegration:227:NVbs`). A value that doesn't decode to that form (a name, a UUID, a name or ID base64-encoded by hand) fails with `Relay global id is invalid`; a well-formed but unknown ID fails with `Global ID is invalid`.
- `arize_evaluator` `llm` takes exactly one of `integration_id` and `integration_name`. With a name, `integration_id` is Computed: ModifyPlan keeps the prior ID while the name is unchanged and marks it unknown for a new name; apply stores the looked-up ID. Read keeps the name while it resolves to the ID Arize returns, otherwise shows the actual integration's name.
- `arize_space` takes `organization_id` or `organization_name` (ConflictsWith; neither = first organization). With a name, ModifyPlan plans the organization's ID (from state while the name matches the space's organization, case-insensitively) and adds a replace when it resolves to a different organization. Read keeps the name while it matches, otherwise sets the actual organization's name.
- Since v0.3.4, `organization_id` and `integration_id` also accept a name in the ID attribute. State keeps the configured value; the ID is looked up when sent, and Read keeps the name while it still resolves to the ID Arize returns.
- ModifyPlan checks new names at plan time.
- Names match exactly first, then case-insensitively; several matches is an error. Errors list the available names and IDs.
- REST `GET /v2/ai-integrations` filters by `name` (case-insensitive substring) and `space_id` (integrations available to that space; scopings can limit an integration to organizations or spaces), paged with `cursor` / `pagination.next_cursor`.

### Organizations (`resource_organization.go`, `resource_organization_member.go`, `client/organizations.go`)

Verified against the live API (REST `/v2/organizations`, beta):
- Create/update/delete need an account admin key. Names are unique per account, case-sensitive (409 "Organization name is not available"). DELETE deletes everything in the organization; 404 once gone (GET too).
- An unset description is returned as `""`; Read keeps a null in state. `PATCH` rejects `""` (422) and clears with `null`, so updates always send `name` and `description` (`null` for unset or `""`).
- `POST /v2/organizations/{id}/users` upserts a member. `role` must be an object: `{"type": "PREDEFINED", "name": "ADMIN|MEMBER|READ_ONLY|ANNOTATOR"}`; the provider takes `admin`/`member`/`readOnly`/`annotator` (the GraphQL enum, as for spaces). `{"type": "CUSTOM"}` is refused (400 "Custom roles are not yet supported for organization membership"). The annotator rule matches spaces (400). Each upsert returns a new membership ID, so the resource ID is `<organization_id>:<user_id>`.
- Invitation IDs are refused (422 "Invalid user_id format"); Create checks first, as for spaces.
- `DELETE .../users/{user_id}` returns 404 when the user isn't a member; per the API docs it also removes the user from the organization's spaces (not tested).
- REST has no member list, so Read uses GraphQL `AccountOrganization.accountOrganizationUsers` (role, membership, user). Account admins are listed as `ACCOUNT_ADMIN` with a null role even after an explicit add, so Read keeps the configured role for them.
- `node(id)` on a deleted organization returns "Unauthorized access" (`UNAUTHORIZED`), not null or NOT_FOUND, so member Read checks REST `GET /v2/organizations/{id}` first.
- `organization_id` on `arize_organization_member` takes an ID only (no name lookup, unlike `arize_space`).

### Space Roles

Valid space roles: `admin`, `member`, `readOnly`, `annotator`. These are case-sensitive enum values used in mutations.

### Space Members (`resource_space_member.go`, `client/space_members.go`)

Verified against the live API:
- Read finds the user in `Space.spaceUsers` (paged, 50 per page); Delete calls `removeSpaceMember(input: {spaceId, userId})`, which returns a `NOT_FOUND` error (in `extensions.code`) when the membership is already gone.
- Explicit members are listed with `membership: EXPLICIT_MEMBERSHIP` and their role. Account admins are listed as `ACCOUNT_ADMIN` with a null role whether or not they were added explicitly, so Read keeps state for them. A membership isn't a `Node`.
- `node(id)` on a deleted space returns a `NOT_FOUND` error, not null.
- `assignSpaceMembership` also changes the role of an existing member. The `annotator` space role follows the user's account role: users with the Annotator account role can only be annotators ("User's space role cannot be changed to a non-annotator role"), and other users can never be, not even when added fresh ("…cannot be changed to annotator"). `spaceRoleError` explains this.
- Pending invitations (`AccountInvitation:` IDs) can't be added; Create checks `user_id` and says to apply again after the user accepts.
- Import ID is `<space_id>:<user_id>` (global IDs never contain `:`). Read sets email and name for account admins too, but keeps the configured role for them.

### Roles (`resource_role.go`, `client/roles.go`)

GraphQL has no role list or mutations (roles are reachable only via `node(id)` and `SpaceUser.customRole`), so roles use the REST API `/v2/roles`:
- `PATCH` replaces `permissions` as a whole and `"description": null` clears the description; `UpdateRoleInput` always sends all fields.
- Errors are problem-details JSON (`{status, title, detail}`): 409 on duplicate name, 422 on unknown permission, 403 on predefined roles, 404 when missing.
- Predefined roles (`is_predefined`) are read-only; Read errors if a managed role turns out to be predefined.
- `permissions` is a Set since the server's order isn't meaningful.

### SAML IdP (`resource_saml_idp.go`, `client/mutations_saml.go`)

Verified against the live API:
- No delete mutation exists; Delete warns and removes from state only.
- `node(id)` returns null for SAML IdPs, so `GetSAMLIdP` searches `account.samlIdPs`.
- `updateSAMLIdP` replaces the whole IdP: omitted fields reset (email domains, role mappings, defaults). Every apply sends the full config, so the optional attributes are plain Optional (removing one clears it).
- Payloads are `{ error, idp }`; validation failures arrive in `error`, not GraphQL errors. "An error occurred while configuring SAML authentication" usually means an invalid role ID.
- `default_org_role_id` / `default_space_role_id` and mapping `orgRole.roleId` accept only built-in names (`admin`, `member`, `readOnly`, `annotator`); custom role IDs work only in `spaceRbacRolesMap` / `projectRolesMap`.
- `allowLoginWithDefaults: true` requires all four `default*` fields; `false` requires at least one role mapping, and each mapping needs `orgRole` unless `isAccountAdmin`.
- `*Map` fields are `[key, value]` tuple lists; the server sorts `attributesMap` by key. Unset strings come back as `""`.
- REST `/v2/saml-identity-providers` (alpha, from the spec; not tested, since the account has no IdP): in Arize AX, IdP create/update/delete return 403 (on-prem only), so the resource stays on GraphQL. Role mappings do work in AX: `GET/POST .../{idp_id}/role-mappings`, `PATCH/DELETE .../role-mappings/{mapping_id}`, each mapping with a server ID. POST appends at the lowest priority; delete + re-add moves a mapping to the end, and the order matters (first match wins for custom space and project roles). The REST mapping has no `account_role`; it takes `organization: {organization_id, role_id}`, `space_roles: [{space_id, role_id}]` and `project_roles` (`null` = unmanaged, `[]` = managed with none). REST IdP IDs look like the email domain (`example.com`), and may not match GraphQL IdP IDs. A separate per-mapping resource would conflict with `role_mappings` here, because `updateSAMLIdP` replaces every mapping.

### Datasets (`resource_dataset.go`, `client/datasets.go`)

Verified against the live API:
- REST `/v2/datasets`; example create, insert, update, and delete take at most 1000 examples per request (`client.MaxExamplesPerRequest`).
- A column missing from a row is returned as `null`; the client treats `null` as unset, otherwise rows with uneven columns show a change on every plan.
- `PATCH .../examples` is a patch, in place (no new version): columns not sent are kept, and a column sent as `null` is cleared. Updates send `null` for columns no longer in the row.

### Evaluators (`resource_evaluator.go`, `client/evaluators.go`)

API behavior verified against the live API, which the resource depends on:
- Versioned: `editEvaluator` changes only name/description; any config change needs `createEvaluatorVersion` (commit message required). Update compares serialized config inputs to decide whether to publish a version.
- `dataGranularityType` cannot change after creation, so it is `RequiresReplace`.
- Evaluator names and result column names (`config.name`) are unique per space.
- `node(id)` on a deleted evaluator returns "Unauthorized access", not null; `GetEvaluator` confirms absence via `Space.evaluators` before returning `ErrEvaluatorNotFound`. A deleted space (NOT_FOUND or null node in the listing) also means `ErrEvaluatorNotFound`, so its evaluators drop from state; Delete treats an already-gone evaluator as success.
- `integration_name` at plan time: with an unknown `space_id` (space created in the same apply) only checks that some integration has the name, since a name ambiguous across the account may be unique in the space; an unchanged name keeps its ID only while `space_id` is unchanged.
- `Space.evaluators(first: 100)` exceeds the query complexity limit (1000); page size is 50.
- Arize doesn't check `modelName` against the integration's model list when an evaluator is created.
- `llmConfig` input requires all four fields (`integrationId`, `modelName`, `invocationParameters`, `providerParameters`); the server rewrites invocation parameters per provider, so Read keeps the configured values.
- `rails` is ignored by the provider: string input is stored as a single literal element; labels come from `classificationChoices`.
- Code `spanAttributes` is derived from the `evaluate()` signature (input is ignored), so it is computed.
- `editEvaluator` cannot clear a description (`""` and `null` are no-ops), so `description` is Optional+Computed with a ModifyPlan warning.
- Mutation payloads return `config: null`; read back with `GetEvaluator` after create/update.

### Known Limitations

1. **No API key management** - `arize_api_key` and `arize_api_keys` were removed in v0.3.6: they used GraphQL `createApiKey`/`deleteApiKey`/`apiKey`/`apiKeys`, which don't exist (GraphQL has `createUserApiKey`, `createServiceApiKey`, `revokeApiKey`; REST has `/v2/api-keys`), so they never worked. A rewrite would use REST.
2. **Acceptance Tests Not Implemented** - `resource_*_test.go` files have skeleton tests only.
3. **Evaluator Types** - Only template and code evaluators are supported; harness, remote, and System One evaluators are not.

## Development Workflow

### Build & Test

```bash
# Build the provider binary
make build

# Run unit tests
make test

# Run acceptance tests (requires ARIZE_API_KEY env var and TF_ACC=1)
make testacc

# Format code
make fmt

# Build and install to local Terraform plugin directory
# (as seanlee10/arize at the latest git tag, for Terraform's platform, which can differ from Go's)
make install
```

### Distribution & Releases

The provider is published to the Terraform Registry as `seanlee10/arize` (see `PUBLISHING.md`); new GitHub releases are picked up automatically. `make install` and dev overrides use the same address for local builds. Releases are GitHub releases built locally with goreleaser:

```bash
git tag vX.Y.Z && git push origin main vX.Y.Z
GITHUB_TOKEN=$(gh auth token) GPG_FINGERPRINT=<signing key> goreleaser release --clean
```

### Manual Testing with Terraform

```bash
# Set up dev override (so Terraform uses local binary instead of registry)
export TF_CLI_CONFIG_FILE=~/.terraform.d/credentials.tfrc

# Run terraform plan
cd examples/space_test
terraform plan

# Apply changes
terraform apply -auto-approve

# Inspect state
terraform state show arize_space.test
```

### Adding a New Resource

1. Create `internal/provider/resource_<name>.go` implementing:
   - `Metadata()` - sets type name
   - `Schema()` - defines HCL attributes and types
   - `Configure()` - initializes GraphQL client
   - `Create()`, `Read()`, `Update()`, `Delete()` - CRUD logic
   - `ImportState()` - optional, for `terraform import`

2. Add GraphQL operations to `internal/client/`:
   - Model struct in `models.go` or `models_space.go`
   - Query in `queries.go` (for Read)
   - Mutations in `mutations.go` (for Create/Update/Delete)

3. Register in `provider.go`:
   ```go
   func (p *ArizeProvider) Resources(ctx context.Context) []func() resource.Resource {
       return []func() resource.Resource{
           ...existing...
           NewMyResource,  // Add this
       }
   }
   ```

4. Test by creating a `.tf` file in `examples/` and running `terraform plan`.

## Environment & Configuration

**Required Environment Variables**
- `ARIZE_API_KEY` - API key for Arize account (can also be set in provider block)

**Terraform Dev Override** (for local testing)
```hcl
# ~/.terraform.d/credentials.tfrc
provider_installation {
  dev_overrides {
    "seanlee10/arize" = "/path/to/bin"
  }
  direct {}
}
```
Then run Terraform with: `TF_CLI_CONFIG_FILE=~/.terraform.d/credentials.tfrc terraform ...`

## Code Patterns & Conventions

**Resource Models**
- Terraform-side data: `*ResourceModel` (e.g., `UserResourceModel`)
- API-side data: Plain structs (e.g., `User`, `RESTUser`)
- Conversion happens in Create/Read/Update methods

**Error Handling**
- Client methods return `(result, error)`
- Resource methods call `resp.Diagnostics.AddError(title, message)` for user-facing errors
- GraphQL errors are wrapped with context: `fmt.Errorf("failed to create user: %w", err)`

**Null/Computed Values**
- Optional fields: `types.StringValue(value)` or `types.StringNull()`
- Computed-only fields: Set in Read/Create, use `PlanModifiers` for immutability
- Complex objects: Use `types.ObjectValue()` with attribute type map

## Debugging Tips

**Enable Terraform Debug Logging**
```bash
TF_LOG=DEBUG terraform plan
```

**Test GraphQL Queries Directly**
```bash
curl -X POST https://app.arize.com/graphql \
  -H "x-api-key: $ARIZE_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"query": "query { account { users(first: 1) { edges { node { id name email } } } } }"}'
```

**Check Introspection Schema**
Find available queries/mutations/types:
```bash
curl -X POST https://app.arize.com/graphql \
  -H "x-api-key: $ARIZE_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"query": "query { __type(name: \"Mutation\") { fields { name } } }"}'
```

## Common Tasks

**Running a Single Test**
```bash
# Not yet implemented, but would be:
go test -v -run TestAccUserResource ./internal/provider/
```

**Checking GraphQL Response Parsing**
The `client.execute()` method in `graphql.go` handles JSON unmarshaling. If a query fails to parse, add logging there.

**Validating Terraform Syntax**
```bash
terraform validate
```

## Related Files

- `README.md` - User-facing provider documentation
- `go.mod`, `go.sum` - Go dependencies (Terraform Plugin Framework v1.19.0+)
- `.terraformrc` - Dev override configuration (dev-only, don't commit)
- `examples/` - Reference Terraform configurations for each resource
