package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/markdeleapking/terraform-provider-cloudverg/internal/client"
)

var _ datasource.DataSourceWithConfigure = &serversDataSource{}

type serversDataSource struct{ client *client.Client }

type serversModel struct {
	Servers []serverModel `tfsdk:"servers"`
}

type serverModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	State       types.String `tfsdk:"state"`
	Zone        types.String `tfsdk:"zone"`
	Country     types.String `tfsdk:"country"`
	Size        types.String `tfsdk:"size"`
	MonthCents  types.Int64  `tfsdk:"month_cents"`
	Address     types.String `tfsdk:"address"`
	OS          types.String `tfsdk:"os"`
	VCPU        types.Int64  `tfsdk:"vcpu"`
	RAMMB       types.Int64  `tfsdk:"ram_mb"`
	DiskGB      types.Int64  `tfsdk:"disk_gb"`
	PaidThrough types.String `tfsdk:"paid_through"`
}

func newServersDataSource() datasource.DataSource { return &serversDataSource{} }

func (d *serversDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_servers"
}

func (d *serversDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	text := func(s string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: s}
	}
	number := func(s string) schema.Int64Attribute {
		return schema.Int64Attribute{Computed: true, MarkdownDescription: s}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The VergCloud servers of your workspace. A server is ordered and deleted in the console, because an order spends money.",
		Attributes: map[string]schema.Attribute{
			"servers": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "Every server. A deleted one stays in the list for 30 days, so filter on `state`.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id": text("Id of the server."), "name": text("Its name."), "state": text("Its state, such as `running`."), "zone": text("The zone it is in."),
					"country": text("The country it is in."), "size": text("Its size, such as `v4`."), "month_cents": number("Price a month in US cents."),
					"address": text("Its public address, while it has one."), "os": text("Its operating system."), "vcpu": number("Virtual processors."), "ram_mb": number("Memory in MB."),
					"disk_gb": number("Disk in GB."), "paid_through": text("The last day it is paid for."),
				}},
			},
		},
	}
}

func (d *serversDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *serversDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !needClient(d.client, &resp.Diagnostics) {
		return
	}
	list, err := d.client.ListServers(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Could not read the servers", err.Error())
		return
	}
	m := serversModel{Servers: []serverModel{}}
	for _, s := range list {
		m.Servers = append(m.Servers, serverModel{
			ID: types.StringValue(s.ID), Name: types.StringValue(s.Name), State: types.StringValue(s.State), Zone: types.StringValue(s.Zone), Country: types.StringPointerValue(s.Country),
			Size: types.StringValue(s.Size), MonthCents: types.Int64Value(s.MonthCents), Address: types.StringPointerValue(s.Address), OS: types.StringPointerValue(s.OS),
			VCPU: types.Int64PointerValue(s.VCPU), RAMMB: types.Int64PointerValue(s.RAMMB), DiskGB: types.Int64PointerValue(s.DiskGB), PaidThrough: types.StringPointerValue(s.PaidThrough),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
