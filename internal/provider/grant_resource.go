package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/markdeleapking/terraform-provider-cloudverg/internal/client"
)

const (
	grantActive  = "active"
	grantExpired = "expired"
)

var (
	_ resource.ResourceWithConfigure        = &grantResource{}
	_ resource.ResourceWithImportState      = &grantResource{}
	_ resource.ResourceWithConfigValidators = &grantResource{}

	dayShape  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	durations = map[int64]string{3600: "1h", 8 * 3600: "8h", 86400: "1d", 7 * 86400: "7d"}
)

type grantResource struct{ client *client.Client }

type grantModel struct {
	ID        types.String `tfsdk:"id"`
	Network   types.String `tfsdk:"network"`
	From      types.String `tfsdk:"from"`
	To        types.String `tfsdk:"to"`
	Ports     types.String `tfsdk:"ports"`
	Reason    types.String `tfsdk:"reason"`
	Duration  types.String `tfsdk:"duration"`
	Until     types.String `tfsdk:"until"`
	State     types.String `tfsdk:"state"`
	CreatedAt types.String `tfsdk:"created_at"`
	StartsAt  types.String `tfsdk:"starts_at"`
	ExpiresAt types.String `tfsdk:"expires_at"`
}

func newGrantResource() resource.Resource { return &grantResource{} }

func (r *grantResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_shield_access_grant"
}

func (r *grantResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	filled := []validator.String{stringvalidator.LengthAtLeast(1)}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Temporary access on a network, on top of its policy. It ends by itself.\n\n" +
			"The network needs a published policy first. A grant that has expired or was revoked stays in the state with that `state` value, and Terraform does not give the access again by itself. To give it again, change the grant or run `terraform apply -replace`. Any change ends the old grant and makes a new one. Destroying a grant that is still open revokes it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Id of the grant."},
			"network": schema.StringAttribute{Required: true, Validators: filled, PlanModifiers: replace,
				MarkdownDescription: "Short name of the network."},
			"from": schema.StringAttribute{Required: true, Validators: filled, PlanModifiers: replace,
				MarkdownDescription: "Who gets access: `node:NAME`, `tag:NAME` or `group:NAME`."},
			"to": schema.StringAttribute{Required: true, Validators: filled, PlanModifiers: replace,
				MarkdownDescription: "What they may reach: `node:NAME`, `tag:NAME` or `group:NAME`."},
			"ports": schema.StringAttribute{Required: true, Validators: filled, PlanModifiers: replace,
				MarkdownDescription: "Ports, written as in a policy, such as `tcp/22` or `tcp/5432, tcp/6379`."},
			"reason": schema.StringAttribute{Required: true, PlanModifiers: replace,
				Validators:          []validator.String{stringvalidator.UTF8LengthBetween(3, 200)},
				MarkdownDescription: "Why the access is needed, 3 to 200 characters."},
			"duration": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				Validators:          []validator.String{stringvalidator.OneOf("1h", "8h", "1d", "7d")},
				MarkdownDescription: "How long it lasts: `1h`, `8h`, `1d` or `7d`. Set this or `until`."},
			"until": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				Validators:          []validator.String{stringvalidator.RegexMatches(dayShape, "must be a day such as 2027-01-31")},
				MarkdownDescription: "Last day of access as `YYYY-MM-DD`, at most 30 days ahead. It ends at the end of that day, UTC. Set this or `duration`."},
			"state":      schema.StringAttribute{Computed: true, MarkdownDescription: "`active`, `pending`, `expired`, `revoked` or `rejected`."},
			"created_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it was asked for."},
			"starts_at":  schema.StringAttribute{Computed: true, MarkdownDescription: "When it started. Empty while it waits for approval."},
			"expires_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it ends. Empty while it waits for approval."},
		},
	}
}

func (r *grantResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{resourcevalidator.ExactlyOneOf(path.MatchRoot("duration"), path.MatchRoot("until"))}
}

func (r *grantResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m *grantModel) fill(g *client.Grant) {
	m.ID = types.StringValue(g.ID)
	m.State = types.StringValue(g.State)
	m.CreatedAt = types.StringValue(g.CreatedAt)
	m.StartsAt = types.StringPointerValue(g.StartsAt)
	m.ExpiresAt = types.StringPointerValue(g.ExpiresAt)
}

func (r *grantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m grantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	g, err := r.client.CreateGrant(ctx, m.Network.ValueString(), client.GrantInput{
		From: m.From.ValueString(), To: m.To.ValueString(), Ports: m.Ports.ValueString(), Reason: m.Reason.ValueString(),
		Duration: m.Duration.ValueString(), Until: m.Until.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.AddError("Could not give the access", err.Error())
		return
	}
	m.fill(g)
	if g.State == statePending {
		resp.Diagnostics.AddWarning("The access waits for approval", "A second person has to approve it in the console. Nobody has the access until then.")
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *grantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m grantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	imported := m.From.IsNull()
	// Once a grant has ended it never changes again.
	if !imported && m.State.ValueString() != grantActive && m.State.ValueString() != statePending {
		return
	}
	grants, err := r.client.ListGrants(ctx, m.Network.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the grants", err.Error())
		return
	}
	var g *client.Grant
	for i := range grants {
		if grants[i].ID == m.ID.ValueString() {
			g = &grants[i]
		}
	}
	switch {
	case g != nil:
		m.fill(g)
	case imported:
		resp.Diagnostics.AddError("No such grant", fmt.Sprintf("The network's newest 100 grants do not include %q.", m.ID.ValueString()))
		return
	case past(m.ExpiresAt.ValueString()):
		m.State = types.StringValue(grantExpired)
	default:
		// The API lists the newest 100. Dropping it from the state would give the access a second time.
		resp.Diagnostics.AddWarning("The grant is not in the list", fmt.Sprintf("The network's newest 100 grants do not include %q, so its state may be out of date.", m.ID.ValueString()))
		return
	}
	if imported {
		m.From, m.To, m.Ports, m.Reason = types.StringValue(g.From), types.StringValue(g.To), types.StringValue(g.Ports), types.StringValue(g.Reason)
		if d, ok := durations[g.DurationSec]; ok {
			m.Duration = types.StringValue(d)
		} else if g.ExpiresAt != nil && len(*g.ExpiresAt) >= 10 {
			m.Until = types.StringValue((*g.ExpiresAt)[:10])
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func past(t string) bool {
	at, err := time.Parse(time.RFC3339, t)
	return err == nil && time.Now().After(at)
}

// Update is never reached with a real change: every setting makes a new grant.
func (r *grantResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m grantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *grantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m grantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	if s := m.State.ValueString(); s != grantActive && s != statePending {
		return
	}
	// Not found means it has ended already.
	if err := r.client.RevokeGrant(ctx, m.Network.ValueString(), m.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Could not end the access", err.Error())
	}
}

func (r *grantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	network, id, ok := strings.Cut(req.ID, "/")
	if !ok || network == "" || id == "" {
		resp.Diagnostics.AddError("The import id is not right", "Use NETWORK/GRANT_ID, with the id from the API or the state.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("network"), network)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
