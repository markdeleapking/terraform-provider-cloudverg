package provider

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/markdeleapking/terraform-provider-cloudverg/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = &vaultResource{}
	_ resource.ResourceWithImportState    = &vaultResource{}
	_ resource.ResourceWithValidateConfig = &vaultResource{}

	repoShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
)

type vaultResource struct{ client *client.Client }

type vaultModel struct {
	ID            types.String `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	Slug          types.String `tfsdk:"slug"`
	Network       types.String `tfsdk:"network"`
	Primary       types.String `tfsdk:"primary"`
	Replicas      types.Set    `tfsdk:"replicas"`
	Repositories  types.Set    `tfsdk:"repositories"`
	Mode          types.String `tfsdk:"mode"`
	EveryMin      types.Int64  `tfsdk:"every_min"`
	RestoreDays   types.Int64  `tfsdk:"restore_check_every_days"`
	SnapshotYears types.Int64  `tfsdk:"snapshot_years"`
	Port          types.Int64  `tfsdk:"port"`
	CreatedAt     types.String `tfsdk:"created_at"`
}

func newVaultResource() resource.Resource { return &vaultResource{} }

func (r *vaultResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vault"
}

func (r *vaultResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepText := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	keepNumber := []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}
	filled := []validator.String{stringvalidator.LengthAtLeast(1)}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A VergVault vault: git repositories on one of your machines, the primary, copied to others over the private network.\n\n" +
			"Terraform never deletes a repository. Taking out a machine or a repository, and destroying the vault, only stops the copying: the folders stay on every machine. Mirrors, pulls from a git host, object storage and keys are managed in the console.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, PlanModifiers: keepText, MarkdownDescription: "Id of the vault."},
			"slug": schema.StringAttribute{Computed: true, PlanModifiers: keepText, MarkdownDescription: "Short name of the vault, used in its address in the console."},
			"name": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.LengthBetween(1, 60)}, MarkdownDescription: "Name of the vault, up to 60 characters."},
			"network": schema.StringAttribute{Required: true, Validators: filled, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "Short name of the network its machines are on. Changing it makes a new vault."},
			"primary": schema.StringAttribute{Required: true, Validators: filled,
				MarkdownDescription: "Name of the Linux machine people push to. Naming another machine promotes it, and it is given a copy first when it has none. The old primary becomes a copy when it is in `replicas`, and else stops. The keys of mirrors and pulls are then made again on the new primary and must be added on their hosts."},
			"replicas": schema.SetAttribute{Required: true, ElementType: types.StringType, Validators: []validator.Set{setvalidator.ValueStringsAre(filled...)},
				MarkdownDescription: "Names of the Linux machines that keep a copy. May be empty."},
			"repositories": schema.SetAttribute{Required: true, ElementType: types.StringType, Validators: []validator.Set{setvalidator.ValueStringsAre(stringvalidator.RegexMatches(repoShape, "is letters, digits, dots, hyphens and underscores"))},
				MarkdownDescription: "Names of the repositories, without `.git`. The console may keep issues of a repository beside it as `NAME.meta`: such a one is left alone unless you list it."},
			"mode": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepText, Validators: []validator.String{stringvalidator.OneOf("follow", "two_way")},
				MarkdownDescription: "`follow`: copies follow the primary. `two_way`: every machine fetches from every other."},
			"every_min": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepNumber, Validators: []validator.Int64{int64validator.Between(5, 1440)},
				MarkdownDescription: "Minutes between copies, 5 to 1440."},
			"restore_check_every_days": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepNumber, Validators: []validator.Int64{int64validator.OneOf(0, 7, 30, 90)},
				MarkdownDescription: "Days between restore checks: 7, 30 or 90, or 0 for none."},
			"snapshot_years": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepNumber, Validators: []validator.Int64{int64validator.OneOf(1, 2, 3, 5, 7, 10)},
				MarkdownDescription: "Years the monthly snapshots are kept: 1, 2, 3, 5, 7 or 10."},
			"port":       schema.Int64Attribute{Computed: true, PlanModifiers: keepNumber, MarkdownDescription: "Port of the vault's git service on the private network."},
			"created_at": schema.StringAttribute{Computed: true, PlanModifiers: keepText, MarkdownDescription: "When the vault was made."},
		},
	}
}

func (r *vaultResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *vaultResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m vaultModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Primary.IsUnknown() || m.Replicas.IsUnknown() {
		return
	}
	var names []types.String
	resp.Diagnostics.Append(m.Replicas.ElementsAs(ctx, &names, false)...)
	if slices.ContainsFunc(names, func(n types.String) bool { return !n.IsUnknown() && n.Equal(m.Primary) }) {
		resp.Diagnostics.AddAttributeError(path.Root("replicas"), "The primary is also a copy", "Take the primary out of replicas. It holds the vault already.")
	}
}

func words(ctx context.Context, s types.Set, diags *diag.Diagnostics) []string {
	out := []string{}
	diags.Append(s.ElementsAs(ctx, &out, false)...)
	return out
}

// known gives a pointer to a value that is given, and nil for one the console decides.
func known(v types.Int64) *int64 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return v.ValueInt64Pointer()
}

// fill writes what the console says into the model. listed are the repositories Terraform knows: a NAME.meta beside NAME that is not
// one of them was added by the console, and Terraform must not take it out.
func (m *vaultModel) fill(ctx context.Context, v *client.Vault, listed []string, diags *diag.Diagnostics) {
	replicas, repos, all := []string{}, []string{}, map[string]bool{}
	for _, x := range v.Machines {
		if x.Role == "primary" {
			m.Primary = types.StringValue(x.Name)
		} else {
			replicas = append(replicas, x.Name)
		}
	}
	for _, x := range v.Repositories {
		all[x.Name] = true
	}
	for _, x := range v.Repositories {
		if base, ok := strings.CutSuffix(x.Name, ".meta"); ok && all[base] && !slices.Contains(listed, x.Name) {
			continue
		}
		repos = append(repos, x.Name)
	}
	var d diag.Diagnostics
	m.Replicas, d = types.SetValueFrom(ctx, types.StringType, replicas)
	diags.Append(d...)
	m.Repositories, d = types.SetValueFrom(ctx, types.StringType, repos)
	diags.Append(d...)
	m.ID, m.Name, m.Slug, m.Mode, m.CreatedAt = types.StringValue(v.ID), types.StringValue(v.Name), types.StringValue(v.Slug), types.StringValue(v.Mode), types.StringValue(v.CreatedAt)
	m.EveryMin, m.RestoreDays, m.SnapshotYears, m.Port = types.Int64Value(v.EveryMin), types.Int64Value(v.RestoreCheckEveryDays), types.Int64Value(v.SnapshotYears), types.Int64Value(v.Port)
	if m.Network.IsNull() {
		m.Network = types.StringValue(v.Network)
	}
}

func (r *vaultResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m vaultModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	replicas, repos := words(ctx, m.Replicas, &resp.Diagnostics), words(ctx, m.Repositories, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	in := client.VaultInput{Name: m.Name.ValueString(), Network: m.Network.ValueString(), Primary: m.Primary.ValueString(), Replicas: replicas, Repositories: repos,
		EveryMin: known(m.EveryMin), RestoreCheckEveryDays: known(m.RestoreDays)}
	if !m.Mode.IsUnknown() {
		in.Mode = m.Mode.ValueStringPointer()
	}
	years := known(m.SnapshotYears)
	v, err := r.client.CreateVault(ctx, in)
	if err != nil {
		resp.Diagnostics.AddError("Could not make the vault", err.Error())
		return
	}
	m.fill(ctx, v, repos, &resp.Diagnostics)
	// The vault exists from here on, so it goes into the state before anything else can fail.
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if years == nil || *years == v.SnapshotYears || resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.ChangeVault(ctx, v.ID, client.VaultChange{SnapshotYears: years}); err != nil {
		resp.Diagnostics.AddError("The vault was made, but how long snapshots are kept could not be changed", err.Error())
		return
	}
	m.SnapshotYears = types.Int64PointerValue(years)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *vaultResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m vaultModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	listed := []string{}
	if !m.Repositories.IsNull() {
		listed = words(ctx, m.Repositories, &resp.Diagnostics)
	}
	v, err := r.client.GetVault(ctx, m.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the vault", err.Error())
		return
	}
	m.fill(ctx, v, listed, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// changed gives the new value when it is known and not the old one.
func changed(now, old types.Int64) *int64 {
	if now.Equal(old) {
		return nil
	}
	return known(now)
}

func (r *vaultResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, was vaultModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	replicas, repos := words(ctx, m.Replicas, &resp.Diagnostics), words(ctx, m.Repositories, &resp.Diagnostics)
	oldReplicas, oldRepos := words(ctx, was.Replicas, &resp.Diagnostics), words(ctx, was.Repositories, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	id := was.ID.ValueString()
	// ok reports a failure and says whether to go on.
	ok := func(what string, err error) bool {
		if err != nil {
			resp.Diagnostics.AddError(what, err.Error())
		}
		return err == nil
	}
	// out is ok for something taken out: when it was not there any more, that is fine.
	out := func(what string, err error) bool { return client.IsNotFound(err) || ok(what, err) }
	want, have := append([]string{m.Primary.ValueString()}, replicas...), append([]string{was.Primary.ValueString()}, oldReplicas...)
	// New machines first, so one that is to become the primary holds the vault; then the settings and the primary; machines that go, last.
	for _, n := range want {
		if !slices.Contains(have, n) && !ok("Could not add the machine "+n, r.client.AddVaultMachine(ctx, id, n)) {
			return
		}
	}
	change := client.VaultChange{EveryMin: changed(m.EveryMin, was.EveryMin), RestoreCheckEveryDays: changed(m.RestoreDays, was.RestoreDays), SnapshotYears: changed(m.SnapshotYears, was.SnapshotYears)}
	if !m.Name.Equal(was.Name) {
		change.Name = m.Name.ValueStringPointer()
	}
	if !m.Mode.Equal(was.Mode) && !m.Mode.IsUnknown() {
		change.Mode = m.Mode.ValueStringPointer()
	}
	if !m.Primary.Equal(was.Primary) {
		change.Primary = m.Primary.ValueStringPointer()
	}
	if change != (client.VaultChange{}) && !ok("Could not change the vault", r.client.ChangeVault(ctx, id, change)) {
		return
	}
	for _, n := range have {
		if !slices.Contains(want, n) && !out("Could not take out the machine "+n, r.client.RemoveVaultMachine(ctx, id, n)) {
			return
		}
	}
	add := slices.DeleteFunc(slices.Clone(repos), func(n string) bool { return slices.Contains(oldRepos, n) })
	if len(add) > 0 && !ok("Could not add the repositories", r.client.AddVaultRepositories(ctx, id, add)) {
		return
	}
	for _, n := range oldRepos {
		if !slices.Contains(repos, n) && !out("Could not take out the repository "+n, r.client.RemoveVaultRepository(ctx, id, n)) {
			return
		}
	}
	v, err := r.client.GetVault(ctx, id)
	if !ok("The vault was changed, but could not be read back", err) {
		return
	}
	m.fill(ctx, v, repos, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *vaultResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m vaultModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !needClient(r.client, &resp.Diagnostics) {
		return
	}
	if err := r.client.DeleteVault(ctx, m.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Could not stop the vault", err.Error())
	}
}

// ImportState takes the id or the short name. The console answers to both, and the read writes the id down.
func (r *vaultResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
