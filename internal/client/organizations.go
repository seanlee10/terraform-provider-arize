package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

var (
	ErrOrganizationNotFound       = errors.New("organization not found")
	ErrOrganizationMemberNotFound = errors.New("organization member not found")
)

// Organization is an organization from the REST API. An unset description
// is returned as "".
type Organization struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
}

type CreateOrganizationInput struct {
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
}

// UpdateOrganizationInput always sends both fields: a null description
// clears it (the API rejects "").
type UpdateOrganizationInput struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

func (c *RESTClient) GetOrganization(ctx context.Context, orgID string) (*Organization, error) {
	var org Organization
	if err := c.do(ctx, http.MethodGet, "/v2/organizations/"+url.PathEscape(orgID), nil, &org); err != nil {
		if isHTTPNotFound(err) {
			return nil, ErrOrganizationNotFound
		}
		return nil, fmt.Errorf("failed to get organization: %w", err)
	}
	return &org, nil
}

// ListOrganizations returns the organizations the API key can access.
func (c *RESTClient) ListOrganizations(ctx context.Context) ([]Organization, error) {
	var out []Organization
	cursor := ""
	for {
		q := url.Values{"limit": {"100"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Organizations []Organization `json:"organizations"`
			Pagination    struct {
				HasMore    bool   `json:"has_more"`
				NextCursor string `json:"next_cursor"`
			} `json:"pagination"`
		}
		if err := c.do(ctx, http.MethodGet, "/v2/organizations?"+q.Encode(), nil, &page); err != nil {
			return nil, fmt.Errorf("failed to list organizations: %w", err)
		}
		out = append(out, page.Organizations...)
		if !page.Pagination.HasMore || page.Pagination.NextCursor == "" {
			return out, nil
		}
		cursor = page.Pagination.NextCursor
	}
}

func (c *RESTClient) CreateOrganization(ctx context.Context, input *CreateOrganizationInput) (*Organization, error) {
	var org Organization
	if err := c.do(ctx, http.MethodPost, "/v2/organizations", input, &org); err != nil {
		return nil, fmt.Errorf("failed to create organization: %w", err)
	}
	return &org, nil
}

func (c *RESTClient) UpdateOrganization(ctx context.Context, orgID string, input *UpdateOrganizationInput) (*Organization, error) {
	var org Organization
	if err := c.do(ctx, http.MethodPatch, "/v2/organizations/"+url.PathEscape(orgID), input, &org); err != nil {
		return nil, fmt.Errorf("failed to update organization: %w", err)
	}
	return &org, nil
}

// DeleteOrganization deletes the organization and everything in it. An
// organization that is already gone is not an error.
func (c *RESTClient) DeleteOrganization(ctx context.Context, orgID string) error {
	if err := c.do(ctx, http.MethodDelete, "/v2/organizations/"+url.PathEscape(orgID), nil, nil); err != nil {
		if isHTTPNotFound(err) {
			return nil
		}
		return fmt.Errorf("failed to delete organization: %w", err)
	}
	return nil
}

// organizationRoles maps the provider's role names (the GraphQL enum, as for
// space roles) to the REST API's predefined organization roles.
var organizationRoles = map[string]string{
	"admin":     "ADMIN",
	"member":    "MEMBER",
	"readOnly":  "READ_ONLY",
	"annotator": "ANNOTATOR",
}

type organizationRoleAssignment struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

// AddOrganizationUser adds the user to the organization with a predefined
// role (admin, member, readOnly, annotator), or changes the role of an
// existing member. Custom roles are refused by the API for organizations.
func (c *RESTClient) AddOrganizationUser(ctx context.Context, orgID, userID, role string) error {
	restRole, ok := organizationRoles[role]
	if !ok {
		return fmt.Errorf("unknown organization role %q (valid: admin, member, readOnly, annotator)", role)
	}
	body := struct {
		UserID string                     `json:"user_id"`
		Role   organizationRoleAssignment `json:"role"`
	}{userID, organizationRoleAssignment{Type: "PREDEFINED", Name: restRole}}
	path := "/v2/organizations/" + url.PathEscape(orgID) + "/users"
	if err := c.do(ctx, http.MethodPost, path, body, nil); err != nil {
		return fmt.Errorf("failed to add organization user: %w", err)
	}
	return nil
}

// RemoveOrganizationUser removes the user from the organization and its
// spaces. A membership (or organization) that is already gone is not an
// error.
func (c *RESTClient) RemoveOrganizationUser(ctx context.Context, orgID, userID string) error {
	path := "/v2/organizations/" + url.PathEscape(orgID) + "/users/" + url.PathEscape(userID)
	if err := c.do(ctx, http.MethodDelete, path, nil, nil); err != nil {
		if isHTTPNotFound(err) {
			return nil
		}
		return fmt.Errorf("failed to remove organization user: %w", err)
	}
	return nil
}

func isHTTPNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// OrganizationUser is an entry in AccountOrganization.accountOrganizationUsers.
// As in spaces, account admins are listed with membership ACCOUNT_ADMIN and no
// role whether or not they were also added explicitly.
type OrganizationUser struct {
	Role       *string `json:"role"`
	Membership string  `json:"membership"`
	User       User    `json:"user"`
}

func (o *OrganizationUser) IsExplicit() bool {
	return o.Membership == "EXPLICIT_MEMBERSHIP"
}

const organizationUsersQuery = `
query OrganizationUsers($id: ID!, $after: String) {
  node(id: $id) {
    ... on AccountOrganization {
      accountOrganizationUsers(first: 50, after: $after) {
        pageInfo { hasNextPage endCursor }
        edges { node { role membership user { id email name } } }
      }
    }
  }
}
`

// GetOrganizationUser returns the user's entry in the organization, or
// ErrOrganizationMemberNotFound if the user isn't listed. The REST API has no
// member list. node(id) on a deleted organization returns "Unauthorized
// access", so callers check that the organization exists first.
func (c *Client) GetOrganizationUser(ctx context.Context, orgID, userID string) (*OrganizationUser, error) {
	var after interface{}
	for {
		var result struct {
			Node *struct {
				Users struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Edges []struct {
						Node OrganizationUser `json:"node"`
					} `json:"edges"`
				} `json:"accountOrganizationUsers"`
			} `json:"node"`
		}
		vars := map[string]interface{}{"id": orgID, "after": after}
		if err := c.execute(ctx, organizationUsersQuery, vars, &result); err != nil {
			return nil, fmt.Errorf("failed to list organization users: %w", err)
		}
		if result.Node == nil {
			return nil, ErrOrganizationMemberNotFound
		}
		for _, e := range result.Node.Users.Edges {
			if e.Node.User.ID == userID {
				ou := e.Node
				return &ou, nil
			}
		}
		page := result.Node.Users.PageInfo
		if !page.HasNextPage || page.EndCursor == "" {
			return nil, ErrOrganizationMemberNotFound
		}
		after = page.EndCursor
	}
}
