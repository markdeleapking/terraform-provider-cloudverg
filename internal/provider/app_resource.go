package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/markdeleapking/terraform-provider-cloudverg/internal/client"
	"github.com/markdeleapking/terraform-provider-cloudverg/internal/verg"
)

var (
	_ resource.ResourceWithConfigure   = &appResource{}
	_ resource.ResourceWithImportState = &appResource{}
	_ resource.ResourceWithModifyPlan  = &appResource{}

	appShape  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,20}$`)
	nodeShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,80}$`)
)

type appResource struct{ client *client.Client }

type appModel struct {
	ID         types.String `tfsdk:"id"`
	Node       types.String `tfsdk:"node"`
	Name       types.String `tfsdk:"name"`
	Spec       types.String `tfsdk:"spec"`
	Protection types.Bool   `tfsdk:"deletion_protection"`
	SpecSHA    types.String `tfsdk:"spec_sha"`
	DeployKey  types.String `tfsdk:"deploy_key"`
}

func newAppResource() resource.Resource { return &appResource{} }

func (r *appResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app"
}

func (r *appResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixed := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An app on one of your own machines, run by VergShip. Every change is signed with your operator key by the `verg` command, so `verg` must be installed and set up where Terraform runs. The provider never reads that key.",
		Attributes: map[string]schema.Attribute{
			"node": schema.StringAttribute{Required: true, PlanModifiers: fixed, MarkdownDescription: "Name of the machine. A change makes a new app there and removes this one.",
				Validators: []validator.String{stringvalidator.RegexMatches(nodeShape, "is the name of a machine")}},
			"name": schema.StringAttribute{Required: true, PlanModifiers: fixed, MarkdownDescription: "Name of the app, the same as in its spec.",
				Validators: []validator.String{stringvalidator.RegexMatches(appShape, "is small letters, digits and dashes, up to 21, starting with a letter")}},
			"spec": schema.StringAttribute{Required: true, MarkdownDescription: "The text of its `verg.toml`, usually `file(\"verg.toml\")`. It never holds a secret, only the names of secrets.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 65536)}},
			"deletion_protection": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "While true, the default, Terraform refuses to remove the app. Removing an app deletes its releases and storage folders for good. Its database stays."},
			"id":         schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Id of the app."},
			"spec_sha":   schema.StringAttribute{Computed: true, MarkdownDescription: "SHA-256 of the signed spec."},
			"deploy_key": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Public key to add to the repository as a read-only deploy key. Empty for a container app."},
		},
	}
}

func (r *appResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan keeps the SHA-256 in the plan while the spec stays the same, so nothing that uses it seems to change.
func (r *appResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var m, old appModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if !resp.Diagnostics.HasError() && m.Spec.Equal(old.Spec) && m.Node.Equal(old.Node) && m.Name.Equal(old.Name) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("spec_sha"), old.SpecSHA)...)
	}
}

func (m *appModel) fill(a *client.App) {
	m.ID, m.SpecSHA, m.DeployKey = types.StringValue(a.ID), types.StringValue(a.SpecSHA), types.StringPointerValue(a.DeployKey)
}

// put signs the spec with verb create or spec, after checking that it is for the app that is named.
func (r *appResource) put(ctx context.Context, verb string, m *appModel) (*client.App, error) {
	err := verg.WithSpec(m.Spec.ValueString(), func(file string) error {
		name, err := verg.AppName(ctx, r.client.Env(), file)
		if err != nil {
			return err
		}
		if name != m.Name.ValueString() {
			return fmt.Errorf("the spec is for the app %q, but name is %q. Nothing was changed", name, m.Name.ValueString())
		}
		_, err = verg.Run(ctx, r.client.Env(), "app", verb, m.Node.ValueString(), "--file", file, "--json")
		return err
	})
	if err != nil {
		return nil, err
	}
	return r.client.GetApp(ctx, m.Node.ValueString(), m.Name.ValueString())
}

func (r *appResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m appModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	if a, err := r.client.GetApp(ctx, m.Node.ValueString(), m.Name.ValueString()); err == nil && a.State != "removed" {
		resp.Diagnostics.AddError("The app is already there", fmt.Sprintf("Bring it under Terraform instead: terraform import ADDRESS %s/%s", m.Node.ValueString(), m.Name.ValueString()))
		return
	} else if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Could not check whether the app exists", err.Error())
		return
	}
	a, err := r.put(ctx, "create", &m)
	if err != nil {
		resp.Diagnostics.AddError("Could not make the app", err.Error())
		return
	}
	m.fill(a)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *appResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m appModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	a, err := r.client.GetApp(ctx, m.Node.ValueString(), m.Name.ValueString())
	if client.IsNotFound(err) || (err == nil && a.State == "removed") {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the app", err.Error())
		return
	}
	// Someone signed another spec outside Terraform. The text here is no longer what runs, so the next plan puts it back.
	if !m.SpecSHA.IsNull() && m.SpecSHA.ValueString() != a.SpecSHA {
		m.Spec = types.StringValue("# changed outside Terraform, SHA-256 " + a.SpecSHA)
	}
	m.fill(a)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *appResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, old appModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	var a *client.App
	var err error
	if m.Spec.Equal(old.Spec) { // only the protection changed: nothing to sign
		a, err = r.client.GetApp(ctx, m.Node.ValueString(), m.Name.ValueString())
	} else {
		a, err = r.put(ctx, "spec", &m)
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not change the app", err.Error())
		return
	}
	m.fill(a)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *appResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m appModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	// Anything but a clear false keeps the app, also a value an import left empty.
	if m.Protection.IsNull() || m.Protection.ValueBool() {
		resp.Diagnostics.AddError("The app is protected", fmt.Sprintf("Removing %s deletes its releases and storage folders for good. Set deletion_protection = false, apply, and then remove it.", m.Name.ValueString()))
		return
	}
	node, name := m.Node.ValueString(), m.Name.ValueString()
	a, err := r.client.GetApp(ctx, node, name)
	if client.IsNotFound(err) || (err == nil && a.State == "removed") {
		return
	}
	if err == nil && a.Live != nil && a.State != "stopped" {
		_, err = verg.Run(ctx, r.client.Env(), "app", "stop", node, name, "--json")
	}
	if err == nil {
		_, err = verg.Run(ctx, r.client.Env(), "app", "remove", node, name, "--yes", "--json")
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not remove the app", err.Error())
	}
}

func (r *appResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	node, name, ok := strings.Cut(req.ID, "/")
	if !ok || !nodeShape.MatchString(node) || !appShape.MatchString(name) {
		resp.Diagnostics.AddError("The import id is not right", "Write it as MACHINE/APP, for example web-1/shop.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("node"), node)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("deletion_protection"), true)...)
}
