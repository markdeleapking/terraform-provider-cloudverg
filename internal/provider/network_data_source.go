package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/markdeleapking/terraform-provider-cloudverg/internal/client"
)

type networkDataSource struct{ client *client.Client }

type networkModel struct {
	Slug             types.String `tfsdk:"slug"`
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	AddressRange     types.String `tfsdk:"address_range"`
	Topology         types.String `tfsdk:"topology"`
	Port             types.Int64  `tfsdk:"port"`
	MTU              types.Int64  `tfsdk:"mtu"`
	ApprovalRequired types.Bool   `tfsdk:"approval_required"`
	KeyExpiryDays    types.Int64  `tfsdk:"key_expiry_days"`
	CreatedAt        types.String `tfsdk:"created_at"`
}

func newNetworkDataSource() datasource.DataSource { return &networkDataSource{} }

func (d *networkDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_network"
}

func (d *networkDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A VergMesh network in your workspace.",
		Attributes: map[string]schema.Attribute{
			"slug": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Short name of the network, as it appears in its console address.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"id":                schema.StringAttribute{Computed: true, MarkdownDescription: "Id of the network."},
			"name":              schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the network."},
			"address_range":     schema.StringAttribute{Computed: true, MarkdownDescription: "Private address range the nodes get their addresses from."},
			"topology":          schema.StringAttribute{Computed: true, MarkdownDescription: "How the nodes connect to each other."},
			"port":              schema.Int64Attribute{Computed: true, MarkdownDescription: "UDP port the nodes listen on."},
			"mtu":               schema.Int64Attribute{Computed: true, MarkdownDescription: "Packet size setting, when one is set."},
			"approval_required": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether a new node waits for approval."},
			"key_expiry_days":   schema.Int64Attribute{Computed: true, MarkdownDescription: "Days until a node key expires, when keys expire."},
			"created_at":        schema.StringAttribute{Computed: true, MarkdownDescription: "When the network was made."},
		},
	}
}

func (d *networkDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *networkDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m networkModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(d.client, &resp.Diagnostics) {
		return
	}
	n, err := d.client.GetNetwork(ctx, m.Slug.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("slug"), "Could not read the network", err.Error())
		return
	}
	m.ID = types.StringValue(n.ID)
	m.Name = types.StringValue(n.Name)
	m.AddressRange = types.StringValue(n.AddressRange)
	m.Topology = types.StringValue(n.Topology)
	m.Port = types.Int64PointerValue(n.Port)
	m.MTU = types.Int64PointerValue(n.MTU)
	m.ApprovalRequired = types.BoolValue(n.ApprovalRequired)
	m.KeyExpiryDays = types.Int64PointerValue(n.KeyExpiryDays)
	m.CreatedAt = types.StringValue(n.CreatedAt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
