package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/markdeleapking/terraform-provider-cloudverg/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = &monitorResource{}
	_ resource.ResourceWithImportState    = &monitorResource{}
	_ resource.ResourceWithValidateConfig = &monitorResource{}
)

type monitorResource struct{ client *client.Client }

type monitorModel struct {
	ID       types.String `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	Kind     types.String `tfsdk:"kind"`
	Target   types.String `tfsdk:"target"`
	Interval types.Int64  `tfsdk:"interval_sec"`
	Keyword  types.String `tfsdk:"keyword"`
	Public   types.Bool   `tfsdk:"public"`
	Tags     types.Set    `tfsdk:"tags"`
}

func newMonitorResource() resource.Resource { return &monitorResource{} }

func (r *monitorResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitor"
}

func (r *monitorResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixed := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A VergMind monitor: it checks a website, a port, a name or a certificate from outside and opens an incident when it fails. Settings that are not here, such as the alert rules, stay as they are in the console.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{Required: true, PlanModifiers: fixed, MarkdownDescription: "Name of the monitor, used once in the workspace. A new name makes a new monitor.", Validators: []validator.String{stringvalidator.LengthBetween(1, 120)}},
			"kind": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("http"), PlanModifiers: fixed, MarkdownDescription: "What it checks: `http` (the default), `tcp`, `ping`, `tls`, `dns` or `domain`.",
				Validators: []validator.String{stringvalidator.OneOf("http", "tcp", "ping", "tls", "dns", "domain")}},
			"target":       schema.StringAttribute{Required: true, MarkdownDescription: "What it checks: a web address for `http`, `host:port` for `tcp`, otherwise a name.", Validators: []validator.String{stringvalidator.LengthBetween(1, 2000)}},
			"interval_sec": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, MarkdownDescription: "Seconds between two checks. Your plan decides the shortest. Not for `domain`.", Validators: []validator.Int64{int64validator.Between(10, 86400)}},
			"keyword":      schema.StringAttribute{Optional: true, MarkdownDescription: "Text the page must hold. Only for `http`.", Validators: []validator.String{stringvalidator.LengthBetween(1, 200)}},
			"public":       schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "Show it on the public status page."},
			"tags":         schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Tags of the monitor.", Validators: []validator.Set{setvalidator.SizeBetween(1, 20)}},
			"id":           schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Id of the monitor."},
		},
	}
}

func (r *monitorResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *monitorResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m monitorModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Kind.IsUnknown() {
		return
	}
	kind := m.Kind.ValueString()
	if !m.Keyword.IsNull() && kind != "" && kind != "http" {
		resp.Diagnostics.AddAttributeError(path.Root("keyword"), "keyword is only for http", "Leave keyword out for a "+kind+" monitor.")
	}
	if !m.Interval.IsNull() && kind == "domain" {
		resp.Diagnostics.AddAttributeError(path.Root("interval_sec"), "A domain monitor has no interval", "Leave interval_sec out.")
	}
}

// entry writes the settings of the model over the ones the monitor has now.
func (m *monitorModel) entry(ctx context.Context, now client.Monitor, diags *diag.Diagnostics) client.Monitor {
	e := client.Monitor{}
	for k, v := range now {
		e[k] = v
	}
	e["name"], e["kind"], e["target"] = m.Name.ValueString(), m.Kind.ValueString(), m.Target.ValueString()
	if !m.Interval.IsNull() && !m.Interval.IsUnknown() {
		e["interval_sec"] = m.Interval.ValueInt64()
	}
	if m.Keyword.IsNull() {
		delete(e, "keyword")
		delete(e, "keyword_absent")
	} else {
		e["keyword"] = m.Keyword.ValueString()
	}
	if m.Public.ValueBool() {
		e["public"] = true
	} else {
		delete(e, "public")
	}
	if m.Tags.IsNull() {
		delete(e, "tags")
	} else {
		e["tags"] = words(ctx, m.Tags, diags)
	}
	return e
}

// same says whether two targets are one: the console writes an address in its own full form.
func same(a, b string) bool {
	plain := func(s string) string {
		return strings.TrimSuffix(strings.TrimSpace(s), "/")
	}
	return plain(a) == plain(b)
}

func (m *monitorModel) fill(ctx context.Context, e client.Monitor, diags *diag.Diagnostics) {
	m.Name, m.Kind = types.StringValue(e.Text("name")), types.StringValue(e.Text("kind"))
	if m.Target.IsNull() || !same(m.Target.ValueString(), e.Text("target")) {
		m.Target = types.StringValue(e.Text("target"))
	}
	m.Interval = types.Int64Null()
	if n, ok := e["interval_sec"].(float64); ok {
		m.Interval = types.Int64Value(int64(n))
	}
	m.Keyword = types.StringNull()
	if e.Text("keyword") != "" {
		m.Keyword = types.StringValue(e.Text("keyword"))
	}
	on, _ := e["public"].(bool)
	m.Public, m.Tags = types.BoolValue(on), types.SetNull(types.StringType)
	if list, _ := e["tags"].([]any); len(list) > 0 {
		names := []string{}
		for _, t := range list {
			names = append(names, fmt.Sprint(t))
		}
		tags, d := types.SetValueFrom(ctx, types.StringType, names)
		diags.Append(d...)
		m.Tags = tags
	}
}

func (r *monitorResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m monitorModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	name := m.Name.ValueString()
	// The file route matches by name, so a monitor that is already there would be changed instead of added.
	id, _, err := r.find(ctx, "", name)
	if err != nil {
		resp.Diagnostics.AddError("Could not read the monitors", err.Error())
		return
	}
	if id != "" {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "A monitor with this name is already there", "Bring it under Terraform with terraform import and its id, or pick another name.")
		return
	}
	entry := m.entry(ctx, nil, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	// This route refuses a value it would have to change, such as an interval that is too short for the plan.
	if err := r.client.PutMonitor(ctx, entry); err != nil {
		resp.Diagnostics.AddError("Could not add the monitor", err.Error())
		return
	}
	id, now, err := r.find(ctx, "", name)
	if err == nil && now == nil {
		err = fmt.Errorf("the console does not list %q after adding it", name)
	}
	if err != nil {
		resp.Diagnostics.AddError("The monitor was added but could not be read back", err.Error()+". Bring it under Terraform with terraform import.")
		return
	}
	m.ID = types.StringValue(id)
	m.fill(ctx, now, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// find reads the id and settings of a monitor by its id, or by its name when it has no id yet.
func (r *monitorResource) find(ctx context.Context, id, name string) (string, client.Monitor, error) {
	list, err := r.client.ListMonitors(ctx)
	if err != nil {
		return "", nil, err
	}
	for _, m := range list {
		if (id != "" && m.Text("id") == id) || (id == "" && m.Text("name") == name) {
			entry, err := r.client.MonitorEntry(ctx, m.Text("name"))
			return m.Text("id"), entry, err
		}
	}
	return "", nil, nil
}

func (r *monitorResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m monitorModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	id, now, err := r.find(ctx, m.ID.ValueString(), "")
	if err == nil && id != "" && now == nil {
		err = fmt.Errorf("monitor %s is of a kind that Terraform cannot hold", id)
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the monitor", err.Error())
		return
	}
	if id == "" {
		resp.State.RemoveResource(ctx)
		return
	}
	m.fill(ctx, now, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *monitorResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m monitorModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	now, err := r.client.MonitorEntry(ctx, m.Name.ValueString())
	if err == nil && now == nil {
		err = fmt.Errorf("there is no monitor called %q any more", m.Name.ValueString())
	}
	if err == nil {
		err = r.client.PutMonitor(ctx, m.entry(ctx, now, &resp.Diagnostics))
	}
	if err == nil {
		now, err = r.client.MonitorEntry(ctx, m.Name.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not change the monitor", err.Error())
		return
	}
	m.fill(ctx, now, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *monitorResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m monitorModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	if err := r.client.DeleteMonitor(ctx, m.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Could not remove the monitor", err.Error())
	}
}

func (r *monitorResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
