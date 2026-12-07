package provider

import (
	"testing"

	"github.com/arize-ai/terraform-provider-arize/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestApplyOrganization_Description(t *testing.T) {
	tests := []struct {
		name  string
		state types.String
		api   string
		want  types.String
	}{
		{"unset stays null", types.StringNull(), "", types.StringNull()},
		{"empty string stays empty", types.StringValue(""), "", types.StringValue("")},
		{"set in Arize shows up", types.StringNull(), "from UI", types.StringValue("from UI")},
		{"cleared in Arize shows up", types.StringValue("old"), "", types.StringValue("")},
		{"changed in Arize shows up", types.StringValue("old"), "new", types.StringValue("new")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := OrganizationResourceModel{Description: tt.state}
			applyOrganization(&data, &client.Organization{ID: "o1", Name: "Eng", Description: tt.api})
			if !data.Description.Equal(tt.want) {
				t.Fatalf("description = %v, want %v", data.Description, tt.want)
			}
		})
	}
}

func TestOrganizationDescription_EmptyIsNull(t *testing.T) {
	if organizationDescription(types.StringValue("")) != nil || organizationDescription(types.StringNull()) != nil {
		t.Fatal("want nil for \"\" and null (the API rejects \"\"; null clears)")
	}
	if d := organizationDescription(types.StringValue("x")); d == nil || *d != "x" {
		t.Fatalf("got %v, want x", d)
	}
}

func TestApplyOrganizationUser_ExplicitMemberRefreshesRole(t *testing.T) {
	data := OrganizationMemberResourceModel{Role: types.StringValue("member")}

	applyOrganizationUser(&data, &client.OrganizationUser{
		Role: strPtr("readOnly"), Membership: "EXPLICIT_MEMBERSHIP",
		User: client.User{ID: "u1", Email: "u1@x.com", Name: "U One"},
	})

	if data.Role.ValueString() != "readOnly" || data.Email.ValueString() != "u1@x.com" || data.Name.ValueString() != "U One" {
		t.Fatalf("applyOrganizationUser() = %+v, want role readOnly, email and name from Arize", data)
	}
}

func TestApplyOrganizationUser_AccountAdminKeepsRole(t *testing.T) {
	data := OrganizationMemberResourceModel{Role: types.StringValue("readOnly")}

	applyOrganizationUser(&data, &client.OrganizationUser{Membership: "ACCOUNT_ADMIN", User: client.User{ID: "admin"}})

	if data.Role.ValueString() != "readOnly" {
		t.Fatalf("role = %q, want state kept (Arize hides an admin's explicit role)", data.Role.ValueString())
	}
}
