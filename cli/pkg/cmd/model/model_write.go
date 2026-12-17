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
	"errors"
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

// routingNone removes a Model's routing on update.
const routingNone = "none"

// routingPolicies are the routers gateways ship.
var routingPolicies = []string{string(amsvc.ModelRoundRobin), string(amsvc.ModelWeightedRoundRobin)}

// ModelWriteOptions carries `model create` and `model update`. The *Set
// fields record which flags were given, so update changes only those.
type ModelWriteOptions struct {
	IO     *iostreams.IOStreams
	Client clientFn
	Scope  render.Scope

	Name        string
	DisplayName string
	Description string
	ModelName   string
	Version     string
	Targets     []string
	Endpoints   []string
	Routing     string
	Gateways    []string

	DisplayNameSet, DescriptionSet, ModelNameSet, VersionSet, TargetsSet, EndpointsSet, RoutingSet bool
}

func modelWriteFlags(cmd *cobra.Command, o *ModelWriteOptions, create bool) {
	cmd.Flags().StringVar(&o.DisplayName, "display-name", "", "Human-readable name")
	cmd.Flags().StringVar(&o.Description, "description", "", "Description")
	cmd.Flags().StringVar(&o.ModelName, "model-name", "", "The name clients send in `model`; unique in the organization")
	cmd.Flags().StringVar(&o.Version, "version", "", "Version, such as v1.0")
	cmd.Flags().StringSliceVar(&o.Targets, "target", nil,
		"LLM provider and the model name it knows, as <provider>:<model>; repeatable, the first is the default")
	cmd.Flags().StringSliceVar(&o.Endpoints, "endpoints", nil, "Model endpoints that serve the Model (default: the built-in openai)")
	routingHelp := "Routing policy, required with 2+ targets: " + strings.Join(routingPolicies, " or ")
	if !create {
		routingHelp += ", or none to remove it"
	}
	cmd.Flags().StringVar(&o.Routing, "routing", "", routingHelp)
	_ = cmd.RegisterFlagCompletionFunc("routing", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return routingPolicies, cobra.ShellCompDirectiveNoFileComp
	})
}

func (o *ModelWriteOptions) markSet(cmd *cobra.Command) {
	ch := cmd.Flags().Changed
	o.DisplayNameSet, o.DescriptionSet, o.ModelNameSet = ch("display-name"), ch("description"), ch("model-name")
	o.VersionSet, o.TargetsSet, o.EndpointsSet, o.RoutingSet = ch("version"), ch("target"), ch("endpoints"), ch("routing")
}

// NewModelCreateCmd builds "model create".
func NewModelCreateCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ModelWriteOptions{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "create <name> --display-name <name> --target <provider>:<model>...",
		Short: "Create a Model",
		Long: "Create a Model. --model-name defaults to <name>. With --gateways the Model is also placed on " +
			"those gateways, in a second call; if that call fails the Model exists and is not deployed, so " +
			"retry with 'amctl model deploy'. Aliases and routing params need a document: see 'amctl apply'.",
		Example: "  amctl model create chat --display-name Chat --target openai-main:gpt-4o-mini --gateways dev-gw",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.markSet(cmd)
			opts.Scope = f.Scope("", "")
			return runModelCreate(cmd.Context(), opts)
		},
	}
	modelWriteFlags(cmd, opts, true)
	cmd.Flags().StringSliceVar(&opts.Gateways, "gateways", nil, "Gateways to place the Model on, as 'amctl gateway list' shows them")
	completeGateways(cmd, f)
	return cmd
}

// NewModelUpdateCmd builds "model update".
func NewModelUpdateCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ModelWriteOptions{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "update <name>",
		Short: "Change a Model",
		Long: "Change the fields given and keep the rest. --target and --endpoints replace the whole list. " +
			"The server refuses a change the gateways the Model is placed on cannot serve, and a change to a " +
			"field a module manages; its message says why.",
		Example: "  amctl model update chat --target openai-main:gpt-4o --target anthropic-main:claude-sonnet --routing model-round-robin",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.markSet(cmd)
			opts.Scope = f.Scope("", "")
			return runModelUpdate(cmd.Context(), opts)
		},
	}
	modelWriteFlags(cmd, opts, false)
	return cmd
}

// parseTargets reads --target values: the provider handle, then the model
// name after the first ':' (model names may hold ':' themselves).
func parseTargets(raw []string) ([]amsvc.ModelTarget, []string) {
	var out []amsvc.ModelTarget
	var v []string
	for _, r := range raw {
		provider, name, ok := strings.Cut(strings.TrimSpace(r), ":")
		if !ok || strings.TrimSpace(provider) == "" || strings.TrimSpace(name) == "" {
			v = append(v, fmt.Sprintf("--target %q must be <provider>:<model>", r))
			continue
		}
		out = append(out, amsvc.ModelTarget{Provider: strings.TrimSpace(provider), Name: strings.TrimSpace(name)})
	}
	return out, v
}

func validateModelWrite(o *ModelWriteOptions, create bool) ([]amsvc.ModelTarget, error) {
	var v []string
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return nil, err
	}
	targets, tv := parseTargets(o.Targets)
	v = append(v, tv...)
	if create {
		if strings.TrimSpace(o.DisplayName) == "" {
			v = append(v, "--display-name is required")
		}
		if len(o.Targets) == 0 {
			v = append(v, "at least one --target is required")
		}
	} else if noneSet(o.DisplayNameSet, o.DescriptionSet, o.ModelNameSet, o.VersionSet, o.TargetsSet, o.EndpointsSet, o.RoutingSet) {
		v = append(v, "nothing to change: give at least one flag")
	}
	if o.TargetsSet && len(o.Targets) == 0 {
		v = append(v, "--target needs at least one value")
	}
	if o.Routing != "" && !slices.Contains(routingPolicies, o.Routing) && (create || o.Routing != routingNone) {
		v = append(v, fmt.Sprintf("--routing must be one of: %s", strings.Join(routingPolicies, ", ")))
	}
	v = append(v, gatewayViolations(o.Gateways)...)
	if len(v) > 0 {
		return nil, cmdutil.FlagErrors(v)
	}
	return targets, nil
}

// applyModelFlags writes the given flags into spec.
func applyModelFlags(o *ModelWriteOptions, spec *amsvc.ModelSpec, targets []amsvc.ModelTarget) {
	if o.DisplayNameSet {
		spec.DisplayName = o.DisplayName
	}
	if o.DescriptionSet {
		spec.Description = &o.Description
	}
	if o.ModelNameSet {
		spec.ModelName = o.ModelName
	}
	if o.VersionSet {
		spec.Version = o.Version
	}
	if o.TargetsSet {
		spec.Targets = targets
	}
	if o.EndpointsSet {
		eps := splitList(o.Endpoints)
		spec.Endpoints = &eps
	}
	switch {
	case !o.RoutingSet:
	case o.Routing == routingNone || o.Routing == "":
		spec.Routing = nil
	default:
		r := &amsvc.ModelRouting{}
		if spec.Routing != nil && string(spec.Routing.Policy.Name) == o.Routing {
			r.Params = spec.Routing.Params
		}
		r.Policy.Name = amsvc.ModelRoutingPolicyName(o.Routing)
		r.Policy.Version = amsvc.V1
		spec.Routing = r
	}
}

func runModelCreate(ctx context.Context, o *ModelWriteOptions) error {
	targets, err := validateModelWrite(o, true)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	doc := amsvc.ModelDocument{
		ApiVersion: amsvc.ModelDocumentApiVersion(apiVersion),
		Kind:       amsvc.ModelDocumentKindModel,
		Metadata:   amsvc.DocumentMetadata{Name: o.Name},
		Spec:       amsvc.ModelSpec{ModelName: o.Name, Version: defaultVersion},
	}
	o.DisplayNameSet, o.TargetsSet = true, true
	applyModelFlags(o, &doc.Spec, targets)
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	resp, err := c.CreateModelWithResponse(ctx, doc)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if resp.JSON201 == nil {
		return render.Error(o.IO, o.Scope, serverError(resp.HTTPResponse, resp.Body,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON409, resp.JSON500)))
	}
	res := ModelCreateResult{ModelDocument: resp.JSON201}
	if handles := gatewayHandles(o.Gateways); len(handles) > 0 {
		saved, err := putModelPlacement(ctx, c, o.Name, amsvc.ModelGatewayConfig{Gateways: &handles})
		if err != nil {
			return render.Error(o.IO, o.Scope, notPlaced(kindModel, o.Name, handles, err))
		}
		res.GatewayConfig = saved
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, res)
	}
	cs := o.IO.StderrColorScheme()
	fmt.Fprintf(o.IO.ErrOut, "%s Created Model %s (clients send model %q)\n", cs.SuccessIcon(), o.Name, resp.JSON201.Spec.ModelName)
	if res.GatewayConfig != nil {
		fmt.Fprintf(o.IO.ErrOut, "  Gateways: %s\n", strings.Join(*res.GatewayConfig.Gateways, ", "))
		printWarnings(o.IO, res.GatewayConfig.Warnings)
	}
	return nil
}

// ModelCreateResult is the JSON data of `model create`: the Model, with its
// saved gateway config when --gateways made the second call.
type ModelCreateResult struct {
	*amsvc.ModelDocument
	GatewayConfig *amsvc.ModelGatewayConfig `json:"gatewayConfig,omitempty"`
}

// notPlaced says the resource was created and not placed, keeping the
// server's code, and names the command that retries the placement.
func notPlaced(k kind, name string, handles []string, cause error) clierr.CLIError {
	out := clierr.CLIError{Code: clierr.ServerError, AdditionalData: map[string]any{"name": name, "created": true, "deployed": false}}
	reason := cause.Error()
	var ce clierr.CLIError
	if errors.As(cause, &ce) {
		out.Status, out.Code, out.Reason, reason = ce.Status, ce.Code, ce.Reason, ce.Message
	}
	out.Message = fmt.Sprintf("%s %s exists and is not deployed: %s. Retry with: amctl %s deploy %s --gateways %s",
		k.noun(), name, reason, k.group(), cmdutil.ShellArg(name), cmdutil.ShellArg(strings.Join(handles, ",")))
	return out
}

func runModelUpdate(ctx context.Context, o *ModelWriteOptions) error {
	targets, err := validateModelWrite(o, false)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	got, err := c.GetModelWithResponse(ctx, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if got.JSON200 == nil {
		return render.Error(o.IO, o.Scope, serverError(got.HTTPResponse, got.Body, cmdutil.FirstNonNil(got.JSON401, got.JSON404, got.JSON500)))
	}
	doc := *got.JSON200
	doc.Status = nil
	applyModelFlags(o, &doc.Spec, targets)
	resp, err := c.UpdateModelWithResponse(ctx, o.Name, doc)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if resp.JSON200 == nil {
		return render.Error(o.IO, o.Scope, serverError(resp.HTTPResponse, resp.Body,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON409, resp.JSON500)))
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, resp.JSON200)
	}
	fmt.Fprintf(o.IO.ErrOut, "%s Updated Model %s\n", o.IO.StderrColorScheme().SuccessIcon(), o.Name)
	return nil
}
