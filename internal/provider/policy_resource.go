package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/markdeleapking/terraform-provider-cloudverg/internal/client"
)

const (
	modeWatch    = "watch"
	modeEnforce  = "enforce"
	destroyKeep  = "keep"
	destroyWatch = "watch"
	statePending = "pending"
	// The API keeps this many characters of a policy.
	maxPolicyLength = 200000
	// How many blocked connections a message lists.
	maxListed = 20
)

var (
	_ resource.ResourceWithConfigure   = &policyResource{}
	_ resource.ResourceWithImportState = &policyResource{}
	_ resource.ResourceWithModifyPlan  = &policyResource{}
)

type policyResource struct{ client *client.Client }

type policyModel struct {
	ID                types.String `tfsdk:"id"`
	Network           types.String `tfsdk:"network"`
	Policy            types.String `tfsdk:"policy"`
	Mode              types.String `tfsdk:"mode"`
	Note              types.String `tfsdk:"note"`
	ConfirmDrops      types.Bool   `tfsdk:"confirm_drops"`
	OnDestroy         types.String `tfsdk:"on_destroy"`
	Version           types.Int64  `tfsdk:"version"`
	PublishedAt       types.String `tfsdk:"published_at"`
	PendingApprovalID types.String `tfsdk:"pending_approval_id"`
}

func newPolicyResource() resource.Resource { return &policyResource{} }

func (r *policyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_shield_policy"
}

func (r *policyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The VergShield policy of one network. Use one of these per network.\n\n" +
			"`terraform plan` checks the text against the network as it is now, including the tests written in the policy, and stops on any error. Going from watch to enforce also lists the live connections the policy would stop.\n\n" +
			"If somebody publishes a different policy in the console, the next plan shows the difference and applying puts your version back.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Same as `network`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"network": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Short name of the network. Changing it makes a new resource.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"policy": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The policy text. `file(\"policy.txt\")` keeps it in its own file.",
				Validators:          []validator.String{stringvalidator.UTF8LengthBetween(1, maxPolicyLength)},
			},
			"mode": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(modeWatch),
				MarkdownDescription: "`watch` counts what the policy would stop and stops nothing. `enforce` stops it. Default `watch`.",
				Validators:          []validator.String{stringvalidator.OneOf(modeWatch, modeEnforce)},
			},
			"note": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Note kept with the next published version, up to 200 characters. Changing only the note publishes nothing, unless a change is waiting for approval.",
				Validators:          []validator.String{stringvalidator.UTF8LengthAtMost(200)},
			},
			"confirm_drops": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: "Set to `true` to enforce a policy even though it stops connections seen in the last 24 hours. Default `false`, which makes the plan fail and list them.",
			},
			"on_destroy": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(destroyKeep),
				MarkdownDescription: "What `terraform destroy` does. A published policy cannot be deleted, so `keep` leaves it running and only forgets it, and `watch` publishes the same text in watch mode so it stops nothing. Default `keep`. Apply a change to this before you destroy.",
				Validators:          []validator.String{stringvalidator.OneOf(destroyKeep, destroyWatch)},
			},
			"version": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "Version that is published now.",
			},
			"published_at": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "When that version was published.",
			},
			"pending_approval_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Id of the change that waits for a second person, when the workspace asks for one. Empty once it is published.",
			},
		},
	}
}

func (r *policyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// sameText ignores line ending style and blank space at the end, which mean nothing in a policy.
func sameText(a, b string) bool {
	norm := func(s string) string {
		return strings.TrimRight(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s), " \t\n")
	}
	return norm(a) == norm(b)
}

// mustPublish tells whether going from state to plan needs a publish.
func mustPublish(plan, state *policyModel) bool {
	if !plan.Policy.Equal(state.Policy) || !plan.Mode.Equal(state.Mode) {
		return true
	}
	return state.PendingApprovalID.ValueString() != "" && !plan.Note.Equal(state.Note)
}

func (r *policyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var plan, state *policyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan == nil {
		if state != nil && state.OnDestroy.ValueString() != destroyWatch {
			resp.Diagnostics.AddWarning("The policy stays in place", fmt.Sprintf("A published policy cannot be deleted. Terraform will forget the policy of %q and it keeps running in %s mode. Set on_destroy = \"watch\" and apply first if it should stop blocking.", state.Network.ValueString(), state.Mode.ValueString()))
		}
		return
	}
	sameNetwork := state != nil && plan.Network.Equal(state.Network)
	if sameNetwork && !mustPublish(plan, state) {
		plan.Version, plan.PublishedAt, plan.PendingApprovalID = state.Version, state.PublishedAt, state.PendingApprovalID
		resp.Diagnostics.Append(resp.Plan.Set(ctx, plan)...)
		return
	}
	if r.client == nil || plan.Network.IsUnknown() || plan.Policy.IsUnknown() || plan.Mode.IsUnknown() {
		return
	}
	network := plan.Network.ValueString()
	if !sameNetwork {
		current, err := r.client.GetPolicy(ctx, network)
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("network"), "Could not read the network's policy", err.Error())
			return
		}
		if !mayTakeOver(current, plan.Policy.ValueString()) {
			addTakeOverError(&resp.Diagnostics, network, current.Version)
			return
		}
	}
	check, err := r.client.CheckPolicy(ctx, network, plan.Policy.ValueString(), plan.Mode.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Could not check the policy", err.Error())
		return
	}
	reportCheck(&resp.Diagnostics, check, plan.ConfirmDrops)
}

// mayTakeOver allows a new resource only where no other policy would be replaced without anyone noticing.
func mayTakeOver(current *client.Policy, text string) bool {
	return current.Version == 0 || sameText(current.Published, text)
}

func addTakeOverError(diags *diag.Diagnostics, network string, version int64) {
	diags.AddAttributeError(path.Root("network"), "The network already has a different policy",
		fmt.Sprintf("Version %d is published on %q and its text is not the text in this resource. Import it first, so the plan shows what would change:\n\n  terraform import cloudverg_shield_policy.NAME %s", version, network, network))
}

func reportCheck(diags *diag.Diagnostics, check *client.Check, confirm types.Bool) {
	at := path.Root("policy")
	for _, e := range check.Errors {
		diags.AddAttributeError(at, "The policy has an error", lineText(e))
	}
	for _, f := range check.Tests.Failures {
		diags.AddAttributeError(at, "A policy test fails", lineText(f))
	}
	for _, w := range check.Warnings {
		diags.AddAttributeWarning(at, "Policy warning", lineText(w))
	}
	if check.WouldDrop != nil && check.WouldDrop.Total > 0 {
		text := dropText(check.WouldDrop)
		switch {
		case confirm.ValueBool():
			diags.AddAttributeWarning(at, "Enforcing this policy stops live connections", text)
		case !confirm.IsUnknown():
			diags.AddAttributeError(at, "Enforcing this policy would stop live connections", text+"\n\nAdd rules for the ones you need, or set confirm_drops = true to stop them.")
		}
	} else if !*check.OK && !diags.HasError() {
		diags.AddAttributeError(at, "The policy did not pass the check", "The API gave no reason. Open the policy in the console to see more.")
	}
}

func lineText(i client.Issue) string {
	if i.Line > 0 {
		return fmt.Sprintf("Line %d: %s", i.Line, i.Message)
	}
	return i.Message
}

func dropText(d *client.Drops) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Connections seen in the last 24 hours that it stops: %d", d.Total)
	for i, c := range d.Connections {
		if i == maxListed {
			fmt.Fprintf(&b, "\n  and %d more", len(d.Connections)-maxListed)
			break
		}
		fmt.Fprintf(&b, "\n  %s -> %s %s/%d", c.From, c.To, c.Protocol, c.Port)
	}
	if len(d.SuggestedRules) > 0 {
		b.WriteString("\n\nRules that would let them through:")
		for i, r := range d.SuggestedRules {
			if i == maxListed {
				fmt.Fprintf(&b, "\n  and %d more", len(d.SuggestedRules)-maxListed)
				break
			}
			b.WriteString("\n  " + r)
		}
	}
	return b.String()
}

// publish sends the policy and fills in what the API decides. It returns false when nothing was published or queued.
func (r *policyResource) publish(ctx context.Context, m *policyModel, before *client.Policy, diags *diag.Diagnostics) bool {
	network := m.Network.ValueString()
	res, err := r.client.PublishPolicy(ctx, network, client.PublishInput{
		Text: m.Policy.ValueString(), Mode: m.Mode.ValueString(), Note: m.Note.ValueString(), ConfirmDrops: m.ConfirmDrops.ValueBool(),
	})
	if err != nil {
		diags.AddError("Could not publish the policy", err.Error()+"\n\nThe published policy has not changed. The text may have been saved as the network's draft.")
		return false
	}
	m.ID = types.StringValue(network)
	if res.State == statePending {
		m.Version, m.PublishedAt, m.PendingApprovalID = types.Int64Value(before.Version), publishedAt(before), types.StringValue(res.ID)
		diags.AddWarning("The policy waits for approval", fmt.Sprintf("This workspace asks a second person to approve a policy change. The change to %q is waiting in the console under Versions, and the network keeps its current policy until then.", network))
		return true
	}
	m.Version, m.PublishedAt, m.PendingApprovalID = types.Int64Value(res.Version), types.StringNull(), types.StringNull()
	// The publish answer has no time in it. The policy is live either way, so a failed read here is not an error.
	if now, err := r.client.GetPolicy(ctx, network); err == nil && now.Version == res.Version {
		m.PublishedAt = publishedAt(now)
	}
	return true
}

func publishedAt(p *client.Policy) types.String {
	if p.PublishedAt == "" {
		return types.StringNull()
	}
	return types.StringValue(p.PublishedAt)
}

func (r *policyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m policyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	network := m.Network.ValueString()
	current, err := r.client.GetPolicy(ctx, network)
	if err != nil {
		resp.Diagnostics.AddError("Could not read the network's policy", err.Error())
		return
	}
	if !mayTakeOver(current, m.Policy.ValueString()) {
		addTakeOverError(&resp.Diagnostics, network, current.Version)
		return
	}
	if current.Version > 0 && current.Mode == m.Mode.ValueString() {
		// The same policy is live already: take it over without publishing it again.
		m.ID, m.Version, m.PublishedAt, m.PendingApprovalID = types.StringValue(network), types.Int64Value(current.Version), publishedAt(current), types.StringNull()
	} else if !r.publish(ctx, &m, current, &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *policyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m policyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	network := m.ID.ValueString()
	current, err := r.client.GetPolicy(ctx, network)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the policy", err.Error())
		return
	}
	pending := m.PendingApprovalID.ValueString() != ""
	matches := sameText(current.Published, m.Policy.ValueString()) && current.Mode == m.Mode.ValueString()
	if pending && !matches && current.Version == m.Version.ValueInt64() {
		resp.Diagnostics.AddWarning("The policy still waits for approval", fmt.Sprintf("The change to %q is not published yet. If it was turned down, change the note and apply to ask again.", network))
		return
	}
	if current.Version == 0 {
		resp.State.RemoveResource(ctx)
		return
	}
	m.Network = types.StringValue(network)
	if !sameText(current.Published, m.Policy.ValueString()) {
		m.Policy = types.StringValue(current.Published)
	}
	m.Mode = types.StringValue(current.Mode)
	m.Version = types.Int64Value(current.Version)
	m.PublishedAt = publishedAt(current)
	m.PendingApprovalID = types.StringNull()
	// After an import only the id is known.
	if m.ConfirmDrops.IsNull() {
		m.ConfirmDrops = types.BoolValue(false)
	}
	if m.OnDestroy.IsNull() {
		m.OnDestroy = types.StringValue(destroyKeep)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *policyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state policyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	if mustPublish(&plan, &state) {
		network := plan.Network.ValueString()
		current, err := r.client.GetPolicy(ctx, network)
		if err != nil {
			resp.Diagnostics.AddError("Could not read the network's policy", err.Error())
			return
		}
		if current.Version != state.Version.ValueInt64() {
			resp.Diagnostics.AddError("The policy changed after the plan was made", fmt.Sprintf("The plan was made against version %d of %q and version %d is published now. Nothing was changed. Run terraform plan again to see the difference.", state.Version.ValueInt64(), network, current.Version))
			return
		}
		if !r.publish(ctx, &plan, current, &resp.Diagnostics) {
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *policyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m policyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.OnDestroy.ValueString() != destroyWatch || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	network := m.Network.ValueString()
	current, err := r.client.GetPolicy(ctx, network)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the policy", err.Error())
		return
	}
	if current.Version == 0 || current.Mode != modeEnforce {
		return
	}
	res, err := r.client.PublishPolicy(ctx, network, client.PublishInput{Text: current.Published, Mode: modeWatch, Note: "Removed from Terraform"})
	if err != nil {
		resp.Diagnostics.AddError("Could not put the policy in watch mode", err.Error())
		return
	}
	if res.State == statePending {
		resp.Diagnostics.AddWarning("Watch mode waits for approval", fmt.Sprintf("A second person has to approve the change to %q in the console. The policy keeps blocking until then.", network))
	}
}

func (r *policyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
