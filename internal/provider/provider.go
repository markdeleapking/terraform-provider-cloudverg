// Package provider is the Terraform provider for VergShield.
package provider

import (
	"context"
	"fmt"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/markdeleapking/terraform-provider-cloudverg/internal/client"
)

const (
	envURL = "CLOUDVERG_API_URL"
	envKey = "CLOUDVERG_API_KEY"
)

type cloudvergProvider struct{ version string }

type providerModel struct {
	APIURL types.String `tfsdk:"api_url"`
	APIKey types.String `tfsdk:"api_key"`
}

// New returns the provider for one version.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &cloudvergProvider{version: version} }
}

func (p *cloudvergProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "cloudverg"
	resp.Version = p.version
}

func (p *cloudvergProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Keep VergShield network policy and temporary access in Terraform. A policy is checked against the network during `terraform plan`, so a mistake shows up before anything changes.",
		Attributes: map[string]schema.Attribute{
			"api_url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Address of the API. Read from `" + envURL + "` when not set, and `" + client.DefaultURL + "` when neither is set.",
			},
			"api_key": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "Workspace API key, made in the console under Settings, API keys. It needs write scope to change anything; a read key is enough for `terraform plan`. Read from `" + envKey + "` when not set, which keeps it out of your files.",
			},
		},
	}
}

func (p *cloudvergProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A value that is only known after another resource is applied: nothing can be read or checked yet.
	if cfg.APIURL.IsUnknown() || cfg.APIKey.IsUnknown() {
		resp.Diagnostics.AddWarning("The provider settings are not known yet", "api_url or api_key comes from something that has not been applied. Policies are not checked in this plan.")
		return
	}
	addr, key := firstOf(cfg.APIURL.ValueString(), os.Getenv(envURL), client.DefaultURL), firstOf(cfg.APIKey.ValueString(), os.Getenv(envKey))
	if key == "" {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "No API key", "Set "+envKey+" in the environment, or api_key in the provider block. Make a key in the console under Settings, API keys.")
		return
	}
	c, err := client.New(addr, key, p.version)
	if err != nil {
		resp.Diagnostics.AddError("The provider settings are not right", err.Error())
		return
	}
	resp.ResourceData = c
	resp.DataSourceData = c
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func (p *cloudvergProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{newPolicyResource, newGrantResource, newVaultResource, newAppResource, newReleaseResource, newMonitorResource}
}

func (p *cloudvergProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{newNetworkDataSource, newServersDataSource}
}

// clientFrom reads the client out of the provider data. It is nil until the provider is configured.
func clientFrom(data any, diags *diag.Diagnostics) *client.Client {
	if data == nil {
		return nil
	}
	c, ok := data.(*client.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("Expected a client, got %T. This is a bug in the provider.", data))
	}
	return c
}

func needClient(c *client.Client, diags *diag.Diagnostics) bool {
	if c == nil {
		diags.AddError("The provider is not configured", "api_url or api_key was not known when this ran. Apply what they depend on first.")
		return false
	}
	return true
}
