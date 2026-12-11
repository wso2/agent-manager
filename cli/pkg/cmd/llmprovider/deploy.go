// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package llmprovider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

type DeployOptions struct {
	IO        *iostreams.IOStreams
	Client    func(context.Context) (*amsvc.ClientWithResponses, error)
	MakeScope func(org, proj string) render.Scope

	Scope    render.Scope
	Provider string

	Gateways []string
	// None undeploys the provider everywhere: it sends an explicit empty placement.
	None bool
	// Context and AccessMode replace the provider's current setting when non-empty.
	Context    string
	AccessMode string
}

func NewDeployCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &DeployOptions{
		IO:        f.IOStreams,
		Client:    f.AIGateway,
		MakeScope: f.Scope,
	}
	cmd := &cobra.Command{
		Use:   "deploy <provider> (--gateways <gateway>[,<gateway>...] | --none)",
		Short: "Deploy an LLM provider to gateways",
		Long: "Place an LLM provider on the named gateways, as 'amctl gateway list' shows them. " +
			"The list is the provider's whole placement: a gateway left out is undeployed, " +
			"and --none undeploys the provider from every gateway.\n\n" +
			"The provider's other gateway settings are kept, except --context and --access-mode when given.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The org comes from the token, so --org is ignored.
			opts.Scope = opts.MakeScope("", "")
			opts.Provider = args[0]
			if err := validateDeploy(opts); err != nil {
				return render.Error(opts.IO, opts.Scope, err)
			}
			return runDeploy(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringSliceVar(&opts.Gateways, "gateways", nil, "Names of the gateways to place the provider on (repeatable; one of --gateways or --none is required)")
	cmd.Flags().BoolVar(&opts.None, "none", false, "Undeploy the provider from every gateway")
	cmd.Flags().StringVar(&opts.Context, "context", "", "Replace the API context path (must start with /, no trailing slash)")
	cmd.Flags().StringVar(&opts.AccessMode, "access-mode", "",
		fmt.Sprintf("Replace the route access control: %s", strings.Join(validAccessModes, " or ")))
	_ = cmd.RegisterFlagCompletionFunc("access-mode", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return validAccessModes, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("gateways", func(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return cmdutil.CompleteGateways(cmd, f), cobra.ShellCompDirectiveNoFileComp
	})
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return cmdutil.CompleteLLMProviders(cmd, f), cobra.ShellCompDirectiveNoFileComp
	}
	return cmd
}

func validateDeploy(o *DeployOptions) error {
	if err := cmdutil.ValidatePathParam("provider", o.Provider); err != nil {
		return err
	}
	var v []string
	switch {
	case o.None && len(o.Gateways) > 0:
		v = append(v, "--none and --gateways are mutually exclusive")
	case !o.None && len(o.Gateways) == 0:
		v = append(v, "one of --gateways or --none is required")
	}
	for _, g := range o.Gateways {
		if msg := gatewayViolation(g); msg != "" && !slices.Contains(v, msg) {
			v = append(v, msg)
		}
	}
	if o.Context != "" {
		if msg := contextViolation(o.Context); msg != "" {
			v = append(v, msg)
		}
	}
	if o.AccessMode != "" && !slices.Contains(validAccessModes, o.AccessMode) {
		v = append(v, fmt.Sprintf("--access-mode must be one of: %s", strings.Join(validAccessModes, ", ")))
	}
	if len(v) == 0 {
		return nil
	}
	return cmdutil.FlagErrors(v)
}

// runDeploy reads the provider's gateway config and writes it back with the placement changed: the PUT replaces the
// whole config, so a bare placement would reset the settings the provider already has to their defaults.
func runDeploy(ctx context.Context, o *DeployOptions) error {
	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	got, err := client.GetLLMProviderGatewayConfigWithResponse(ctx, o.Provider)
	if err != nil {
		return render.Error(o.IO, o.Scope, clierr.Newf(clierr.Transport, "%v", err))
	}
	if got.JSON200 == nil {
		return render.Error(o.IO, o.Scope, cmdutil.ErrorFromServer(got.HTTPResponse,
			cmdutil.FirstNonNil(got.JSON401, got.JSON403, got.JSON404, got.JSON500)))
	}

	cfg := *got.JSON200
	handles := gatewayHandles(o.Gateways)
	cfg.Gateways = &handles
	if o.Context != "" {
		cfg.Context = &o.Context
	}
	if o.AccessMode != "" {
		ac := amsvc.LLMAccessControl{Mode: amsvc.LLMAccessControlMode(o.AccessMode)}
		if cfg.AccessControl != nil {
			ac.Exceptions = cfg.AccessControl.Exceptions
		}
		cfg.AccessControl = &ac
	}

	saved, err := putGatewayConfig(ctx, client, o.Provider, cfg)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, saved)
	}
	cs := o.IO.StderrColorScheme()
	_, _ = fmt.Fprintf(o.IO.ErrOut, "%s Saved the gateway config of LLM provider %s\n", cs.SuccessIcon(), o.Provider)
	printGatewayConfigSummary(o.IO, saved)
	return nil
}

// putGatewayConfig replaces a provider's gateway config. Warnings are the server's report and are dropped from the
// body.
func putGatewayConfig(ctx context.Context, client *amsvc.ClientWithResponses, provider string, cfg amsvc.LlmProviderGatewayConfig) (*amsvc.LlmProviderGatewayConfig, error) {
	cfg.Warnings = nil
	resp, err := client.UpdateLLMProviderGatewayConfigWithResponse(ctx, provider, cfg)
	if err != nil {
		return nil, clierr.Newf(clierr.Transport, "%v", err)
	}
	if resp.JSON200 == nil {
		return nil, cmdutil.ErrorFromServer(resp.HTTPResponse,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON403, resp.JSON404, resp.JSON409, resp.JSON500))
	}
	return resp.JSON200, nil
}

// printGatewayConfigSummary lists where the provider is placed and any gateway the save failed on.
func printGatewayConfigSummary(ios *iostreams.IOStreams, cfg *amsvc.LlmProviderGatewayConfig) {
	cs := ios.StderrColorScheme()
	if cfg.Gateways != nil && len(*cfg.Gateways) > 0 {
		_, _ = fmt.Fprintf(ios.ErrOut, "  Gateways: %s\n", strings.Join(*cfg.Gateways, ", "))
	}
	var warnings []string
	if cfg.Warnings != nil {
		warnings = *cfg.Warnings
	}
	for _, w := range warnings {
		_, _ = fmt.Fprintf(ios.ErrOut, "%s %s\n", cs.Yellow("!"), w)
	}
}
