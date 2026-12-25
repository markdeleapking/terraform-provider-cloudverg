package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/markdeleapking/terraform-provider-cloudverg/internal/client"
	"github.com/markdeleapking/terraform-provider-cloudverg/internal/verg"
)

var (
	_ resource.ResourceWithConfigure = &releaseResource{}

	commitShape = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

type releaseResource struct{ client *client.Client }

type releaseModel struct {
	ID      types.String `tfsdk:"id"`
	Node    types.String `tfsdk:"node"`
	App     types.String `tfsdk:"app"`
	Commit  types.String `tfsdk:"commit"`
	SpecSHA types.String `tfsdk:"spec_sha"`
	Release types.String `tfsdk:"release"`
}

func newReleaseResource() resource.Resource { return &releaseResource{} }

func (r *releaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app_release"
}

func (r *releaseResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixed := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The release of an app that is live. It builds a commit and switches to it only when its health path answers. Destroying it changes nothing on the machine: the app keeps running.",
		Attributes: map[string]schema.Attribute{
			"node": schema.StringAttribute{Required: true, PlanModifiers: fixed, MarkdownDescription: "Name of the machine.", Validators: []validator.String{stringvalidator.RegexMatches(nodeShape, "is the name of a machine")}},
			"app":  schema.StringAttribute{Required: true, PlanModifiers: fixed, MarkdownDescription: "Name of the app.", Validators: []validator.String{stringvalidator.RegexMatches(appShape, "is small letters, digits and dashes, up to 21, starting with a letter")}},
			"commit": schema.StringAttribute{Optional: true, MarkdownDescription: "The full commit to build, 40 characters. It must be pushed. Leave it out for a container app: its spec names the image.",
				Validators: []validator.String{stringvalidator.RegexMatches(commitShape, "is a full commit of 40 characters")}},
			"spec_sha": schema.StringAttribute{Optional: true, MarkdownDescription: "Set it to `cloudverg_app.NAME.spec_sha` to deploy again when the spec changes."},
			"id":       schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Machine and app."},
			"release":  schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the live release."},
		},
	}
}

func (r *releaseResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *releaseResource) deploy(ctx context.Context, m *releaseModel) error {
	node, app := m.Node.ValueString(), m.App.ValueString()
	args := []string{"app", "deploy", node, app, "--json"}
	if !m.Commit.IsNull() {
		args = append(args, "--commit", m.Commit.ValueString())
	}
	if _, err := verg.Run(ctx, r.client.Env(), args...); err != nil {
		return err
	}
	a, err := r.client.GetApp(ctx, node, app)
	if err != nil {
		return err
	}
	m.ID, m.Release = types.StringValue(node+"/"+app), types.StringNull()
	if a.Live != nil {
		m.Release = types.StringValue(a.Live.Release)
	}
	return nil
}

func (r *releaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m releaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	if err := r.deploy(ctx, &m); err != nil {
		resp.Diagnostics.AddError("Could not deploy the app", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *releaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m releaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	a, err := r.client.GetApp(ctx, m.Node.ValueString(), m.App.ValueString())
	if client.IsNotFound(err) || (err == nil && (a.State == "removed" || a.Live == nil)) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the app", err.Error())
		return
	}
	m.Release = types.StringValue(a.Live.Release)
	if !m.Commit.IsNull() {
		m.Commit = types.StringPointerValue(a.Live.Commit) // another commit went live outside Terraform: the plan shows it
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *releaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m releaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	if err := r.deploy(ctx, &m); err != nil {
		resp.Diagnostics.AddError("Could not deploy the app", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete forgets the release. What is live stays live: only cloudverg_app removes an app.
func (r *releaseResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {}
