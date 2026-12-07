package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/arize-ai/terraform-provider-arize/internal/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = (*OrganizationMemberResource)(nil)
	_ resource.ResourceWithImportState = (*OrganizationMemberResource)(nil)
)

func NewOrganizationMemberResource() resource.Resource {
	return &OrganizationMemberResource{}
}

// OrganizationMemberResource adds and removes members with REST
// (/v2/organizations/{id}/users) and reads them with GraphQL, since REST has
// no member list.
type OrganizationMemberResource struct {
	client     *client.Client
	restClient *client.RESTClient
}

type OrganizationMemberResourceModel struct {
	ID             types.String `tfsdk:"id"`
	OrganizationID types.String `tfsdk:"organization_id"`
	UserID         types.String `tfsdk:"user_id"`
	Role           types.String `tfsdk:"role"`
	Email          types.String `tfsdk:"email"`
	Name           types.String `tfsdk:"name"`
}

func (r *OrganizationMemberResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization_member"
}

func (r *OrganizationMemberResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a user's membership and role in an Arize organization. " +
			"Destroying it removes the user from the organization **and from all of its spaces**. " +
			"Adding a user to a space with `arize_space_member` also adds them to the organization, " +
			"so this resource is only needed to set the organization role or to add users without a space.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "`<organization_id>:<user_id>`.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"organization_id": schema.StringAttribute{
				MarkdownDescription: "The ID of the organization.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"user_id": schema.StringAttribute{
				MarkdownDescription: "The ID of the user. Must be an active user, not a pending invitation.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"role": schema.StringAttribute{
				MarkdownDescription: "The user's organization role: `admin`, `member`, `readOnly`, or `annotator`. " +
					"Users whose account role is Annotator can only be annotators, and other users can't be. " +
					"Custom roles aren't supported for organizations by the Arize API.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.OneOf("admin", "member", "readOnly", "annotator"),
				},
			},
			"email": schema.StringAttribute{
				MarkdownDescription: "The email of the user (computed).",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the user (computed).",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *OrganizationMemberResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	config, ok := req.ProviderData.(*ArizeProviderModel)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *ArizeProviderModel, got: %T", req.ProviderData),
		)
		return
	}

	r.client = client.New(config.Endpoint.ValueString(), config.APIKey.ValueString())
	r.restClient = client.NewREST(config.RESTEndpoint.ValueString(), config.APIKey.ValueString())
}

func (r *OrganizationMemberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data OrganizationMemberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(r.assign(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	data.ID = types.StringValue(data.OrganizationID.ValueString() + ":" + data.UserID.ValueString())
	data.Email = types.StringNull()
	data.Name = types.StringNull()
	ou, err := r.client.GetOrganizationUser(ctx, data.OrganizationID.ValueString(), data.UserID.ValueString())
	if err != nil {
		// The membership exists; email and name are filled in on the next refresh.
		resp.Diagnostics.AddWarning("Could not read the organization member", err.Error())
	} else {
		applyOrganizationUser(&data, ou)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *OrganizationMemberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data OrganizationMemberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// GraphQL node(id) on a deleted organization is "Unauthorized access",
	// not null, so check that it exists with REST first.
	_, err := r.restClient.GetOrganization(ctx, data.OrganizationID.ValueString())
	if errors.Is(err, client.ErrOrganizationNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read organization", err.Error())
		return
	}

	ou, err := r.client.GetOrganizationUser(ctx, data.OrganizationID.ValueString(), data.UserID.ValueString())
	if errors.Is(err, client.ErrOrganizationMemberNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read organization membership", err.Error())
		return
	}

	applyOrganizationUser(&data, ou)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *OrganizationMemberResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, state OrganizationMemberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Adding an existing member changes their role.
	resp.Diagnostics.Append(r.assign(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Only the role changes in place; keep the computed values from state.
	data.ID = state.ID
	data.Email = state.Email
	data.Name = state.Name
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *OrganizationMemberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data OrganizationMemberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.restClient.RemoveOrganizationUser(ctx, data.OrganizationID.ValueString(), data.UserID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Failed to remove organization member", err.Error())
	}
}

// ImportState takes "<organization_id>:<user_id>" (IDs never contain ":").
func (r *OrganizationMemberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	orgID, userID, ok := strings.Cut(req.ID, ":")
	if !ok || orgID == "" || userID == "" {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected \"<organization_id>:<user_id>\", got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization_id"), orgID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), userID)...)
}

func (r *OrganizationMemberResource) assign(ctx context.Context, data *OrganizationMemberResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics
	if typ, _ := client.GlobalIDType(data.UserID.ValueString()); typ == client.GlobalIDTypeInvitation {
		diags.AddAttributeError(path.Root("user_id"), "User hasn't accepted the invitation yet",
			"user_id is a pending invitation. Arize can only add users to an organization after they accept "+
				"the invitation and sign up. Run terraform apply again once they have; arize_user then reads "+
				"their new user ID.")
		return diags
	}
	err := r.restClient.AddOrganizationUser(ctx, data.OrganizationID.ValueString(), data.UserID.ValueString(), data.Role.ValueString())
	if err != nil {
		diags.AddError("Failed to set organization membership", err.Error())
	}
	return diags
}

// applyOrganizationUser refreshes the model from the user's entry in the
// organization. An account admin's entry hides any explicit membership (no
// role), so the configured role is kept for those.
func applyOrganizationUser(data *OrganizationMemberResourceModel, ou *client.OrganizationUser) {
	data.Email = types.StringValue(ou.User.Email)
	data.Name = types.StringValue(ou.User.Name)
	if ou.IsExplicit() && ou.Role != nil {
		data.Role = types.StringValue(*ou.Role)
	}
}
