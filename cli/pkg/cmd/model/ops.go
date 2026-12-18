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

package model

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/apply/export"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/prompter"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// RemoveOptions carries `delete` and `detach` of either kind.
type RemoveOptions struct {
	IO       *iostreams.IOStreams
	Prompter prompter.Prompter
	Client   clientFn
	Scope    render.Scope
	Kind     kind
	Name     string
	Yes      bool
}

// DeleteResult is the JSON data of a delete.
type DeleteResult struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

func newDeleteCmd(f *cmdutil.Factory, k kind) *cobra.Command {
	opts := &RemoveOptions{IO: f.IOStreams, Prompter: f.Prompter, Client: f.AIGateway, Kind: k}
	long := "Delete a Model by its handle. The AI Gateway removes it from the gateways it is placed on afterwards. " +
		"A Model a module manages (imported from a gateway) is refused; detach it first."
	if k == kindEndpoint {
		long = "Delete a model endpoint by its handle. The server refuses the built-in openai endpoint, an endpoint " +
			"Models still name (MODEL_ENDPOINT_IN_USE, listing them), and one a module manages."
	}
	cmd := &cobra.Command{
		Use:               "delete <name>",
		Short:             "Delete a " + k.noun(),
		Long:              long,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: nameCompletion(f, k),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Name = args[0]
			return runDelete(cmd.Context(), opts)
		},
	}
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Skip confirmation prompt")
	return cmd
}

func runDelete(ctx context.Context, o *RemoveOptions) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if err := confirmDeletion(o.IO, o.Prompter, o.Yes, o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	var resp *http.Response
	var raw []byte
	var typed *amsvc.ErrorResponse
	if o.Kind == kindEndpoint {
		r, err := c.DeleteModelEndpointWithResponse(ctx, o.Name)
		if err != nil {
			return render.Error(o.IO, o.Scope, transport(err))
		}
		resp, raw = r.HTTPResponse, r.Body
		typed = cmdutil.FirstNonNil(r.JSON400, r.JSON401, r.JSON404, cmdutil.ConflictError(r.JSON409), r.JSON500)
	} else {
		r, err := c.DeleteModelWithResponse(ctx, o.Name)
		if err != nil {
			return render.Error(o.IO, o.Scope, transport(err))
		}
		resp, raw = r.HTTPResponse, r.Body
		typed = cmdutil.FirstNonNil(r.JSON401, r.JSON404, r.JSON409, r.JSON500)
	}
	if resp == nil || resp.StatusCode != http.StatusNoContent {
		return render.Error(o.IO, o.Scope, serverError(resp, raw, typed))
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, DeleteResult{Name: o.Name, Deleted: true})
	}
	fmt.Fprintf(o.IO.ErrOut, "%s Deleted %s %s\n", o.IO.StderrColorScheme().SuccessIcon(), o.Kind.noun(), o.Name)
	return nil
}

func newDetachCmd(f *cmdutil.Factory, k kind) *cobra.Command {
	opts := &RemoveOptions{IO: f.IOStreams, Prompter: f.Prompter, Client: f.AIGateway, Kind: k}
	cmd := &cobra.Command{
		Use:   "detach <name>",
		Short: "End a module's management of a " + k.noun(),
		Long: "End a module's management of the " + k.noun() + " (one imported from a gateway): it stays, and " +
			"users may then change or delete it, while a later import of the same name from that gateway is " +
			"refused as a clash. For when the gateway can no longer remove it. The server answers not found " +
			"when no module manages it.",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: nameCompletion(f, k),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Name = args[0]
			return runDetach(cmd.Context(), opts)
		},
	}
	cmd.Flags().BoolVarP(&opts.Yes, "yes", "y", false, "Skip confirmation prompt")
	return cmd
}

func runDetach(ctx context.Context, o *RemoveOptions) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	if err := confirm(o.IO, o.Prompter, o.Yes, "detach", fmt.Sprintf("Detach %s %s from the module that manages it?", o.Kind.noun(), o.Name)); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	var doc any
	if o.Kind == kindEndpoint {
		r, err := c.DetachModelEndpointWithResponse(ctx, o.Name)
		if err != nil {
			return render.Error(o.IO, o.Scope, transport(err))
		}
		if r.JSON200 == nil {
			return render.Error(o.IO, o.Scope, serverError(r.HTTPResponse, r.Body,
				cmdutil.FirstNonNil(r.JSON400, r.JSON401, r.JSON403, r.JSON404, r.JSON500)))
		}
		doc = r.JSON200
	} else {
		r, err := c.DetachModelWithResponse(ctx, o.Name)
		if err != nil {
			return render.Error(o.IO, o.Scope, transport(err))
		}
		if r.JSON200 == nil {
			return render.Error(o.IO, o.Scope, serverError(r.HTTPResponse, r.Body,
				cmdutil.FirstNonNil(r.JSON401, r.JSON403, r.JSON404, r.JSON500)))
		}
		doc = r.JSON200
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, doc)
	}
	fmt.Fprintf(o.IO.ErrOut, "%s Detached %s %s; it is no longer managed by a module\n",
		o.IO.StderrColorScheme().SuccessIcon(), o.Kind.noun(), o.Name)
	return nil
}

// DeployOptions carries `deploy` of either kind.
type DeployOptions struct {
	IO       *iostreams.IOStreams
	Client   clientFn
	Scope    render.Scope
	Kind     kind
	Name     string
	Gateways []string
	// None undeploys everywhere: it sends an explicit empty placement.
	None bool
}

func newDeployCmd(f *cmdutil.Factory, k kind) *cobra.Command {
	opts := &DeployOptions{IO: f.IOStreams, Client: f.AIGateway, Kind: k}
	long := "Place a Model on the named gateways, as 'amctl gateway list' shows them. The list is the whole " +
		"placement: a gateway left out is undeployed, and --none undeploys it everywhere. One gateway per " +
		"environment; each must already serve the Model's endpoints and target providers. The Model's " +
		"policies are kept."
	if k == kindEndpoint {
		long = "Place a model endpoint on the named gateways, as 'amctl gateway list' shows them. The list is the " +
			"whole placement: a gateway left out is undeployed, and --none undeploys it everywhere. One gateway " +
			"per environment. Its security, transformers and policies are kept. The built-in openai endpoint is " +
			"on every gateway that serves Models and cannot be placed."
	}
	cmd := &cobra.Command{
		Use:               "deploy <name> (--gateways <gateway>[,<gateway>...] | --none)",
		Short:             "Place a " + k.noun() + " on gateways",
		Long:              long,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: nameCompletion(f, k),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Name = args[0]
			return runDeploy(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringSliceVar(&opts.Gateways, "gateways", nil, "Gateways to place it on (one of --gateways or --none is required)")
	cmd.Flags().BoolVar(&opts.None, "none", false, "Undeploy it from every gateway")
	completeGateways(cmd, f)
	return cmd
}

func validateDeploy(o *DeployOptions) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return err
	}
	var v []string
	switch {
	case o.None && len(o.Gateways) > 0:
		v = append(v, "--none and --gateways are mutually exclusive")
	case !o.None && len(o.Gateways) == 0:
		v = append(v, "one of --gateways or --none is required")
	}
	v = append(v, gatewayViolations(o.Gateways)...)
	if len(v) > 0 {
		return cmdutil.FlagErrors(v)
	}
	return nil
}

// runDeploy reads the gateway config and writes it back with the placement
// changed: the PUT replaces the whole config, so sending the placement alone
// would clear the settings it already has. Read-only fields are dropped.
func runDeploy(ctx context.Context, o *DeployOptions) error {
	if err := validateDeploy(o); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	handles := gatewayHandles(o.Gateways)
	var saved any
	var placed, warnings *[]string
	if o.Kind == kindEndpoint {
		got, err := c.GetModelEndpointGatewayConfigWithResponse(ctx, o.Name)
		if err != nil {
			return render.Error(o.IO, o.Scope, transport(err))
		}
		if got.JSON200 == nil {
			return render.Error(o.IO, o.Scope, serverError(got.HTTPResponse, got.Body,
				cmdutil.FirstNonNil(got.JSON401, got.JSON403, got.JSON404, got.JSON500)))
		}
		cfg := *got.JSON200
		cfg.Gateways = &handles
		cfg.Deployments, cfg.BaseUrls = nil, nil
		s, err := putEndpointPlacement(ctx, c, o.Name, cfg)
		if err != nil {
			return render.Error(o.IO, o.Scope, err)
		}
		saved, placed, warnings = s, s.Gateways, s.Warnings
	} else {
		got, err := c.GetModelGatewayConfigWithResponse(ctx, o.Name)
		if err != nil {
			return render.Error(o.IO, o.Scope, transport(err))
		}
		if got.JSON200 == nil {
			return render.Error(o.IO, o.Scope, serverError(got.HTTPResponse, got.Body,
				cmdutil.FirstNonNil(got.JSON401, got.JSON403, got.JSON404, got.JSON500)))
		}
		cfg := *got.JSON200
		cfg.Gateways = &handles
		cfg.Deployments = nil
		s, err := putModelPlacement(ctx, c, o.Name, cfg)
		if err != nil {
			return render.Error(o.IO, o.Scope, err)
		}
		saved, placed, warnings = s, s.Gateways, s.Warnings
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, saved)
	}
	fmt.Fprintf(o.IO.ErrOut, "%s Saved the gateway placement of %s %s\n", o.IO.StderrColorScheme().SuccessIcon(), o.Kind.noun(), o.Name)
	gws := "none"
	if placed != nil && len(*placed) > 0 {
		gws = strings.Join(*placed, ", ")
	}
	fmt.Fprintf(o.IO.ErrOut, "  Gateways: %s\n", gws)
	printWarnings(o.IO, warnings)
	return nil
}

// putModelPlacement replaces a Model's gateway config. Warnings are the
// server's report and are not sent.
func putModelPlacement(ctx context.Context, c *amsvc.ClientWithResponses, name string, cfg amsvc.ModelGatewayConfig) (*amsvc.ModelGatewayConfig, error) {
	cfg.Warnings = nil
	resp, err := c.UpdateModelGatewayConfigWithResponse(ctx, name, cfg)
	if err != nil {
		return nil, transport(err)
	}
	if resp.JSON200 == nil {
		return nil, serverError(resp.HTTPResponse, resp.Body,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON403, resp.JSON404, resp.JSON409, resp.JSON500))
	}
	return resp.JSON200, nil
}

// putEndpointPlacement replaces an endpoint's gateway config.
func putEndpointPlacement(ctx context.Context, c *amsvc.ClientWithResponses, name string, cfg amsvc.ModelEndpointGatewayConfig) (*amsvc.ModelEndpointGatewayConfig, error) {
	cfg.Warnings = nil
	resp, err := c.UpdateModelEndpointGatewayConfigWithResponse(ctx, name, cfg)
	if err != nil {
		return nil, transport(err)
	}
	if resp.JSON200 == nil {
		return nil, serverError(resp.HTTPResponse, resp.Body,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON403, resp.JSON404, cmdutil.ConflictError(resp.JSON409), resp.JSON500))
	}
	return resp.JSON200, nil
}

// ExportOptions carries `export` of either kind.
type ExportOptions struct {
	IO     *iostreams.IOStreams
	Client clientFn
	Scope  render.Scope
	Kind   kind
	Name   string
}

func newExportCmd(f *cmdutil.Factory, k kind) *cobra.Command {
	opts := &ExportOptions{IO: f.IOStreams, Client: f.AIGateway, Kind: k}
	docKind := "Model"
	if k == kindEndpoint {
		docKind = "ModelEndpoint"
	}
	return &cobra.Command{
		Use:   "export <name>",
		Short: "Export a " + k.noun() + " as an apply document",
		Long: "Print a " + k.noun() + " as a " + docKind + " document that `amctl apply -f` reads back unchanged, " +
			"including its gateway config under spec.gatewayConfig." + cmdutil.ExportNotes,
		Example:           fmt.Sprintf("  amctl %s export my-%s > my-%s.yaml", k.group(), k.group(), k.group()),
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: nameCompletion(f, k),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Name = args[0]
			return runExport(cmd.Context(), opts)
		},
	}
}

func runExport(ctx context.Context, o *ExportOptions) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	return cmdutil.RunExport(ctx, o.IO, o.Scope, o.Client, o.Kind.noun(), o.Name,
		func(ctx context.Context, c *amsvc.ClientWithResponses) (export.Result, error) {
			if o.Kind == kindEndpoint {
				return export.ModelEndpoint(ctx, c, o.Name)
			}
			return export.Model(ctx, c, o.Name)
		})
}
