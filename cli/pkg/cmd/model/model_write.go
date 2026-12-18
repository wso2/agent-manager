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
	"strings"

	"github.com/wso2/agent-manager/cli/pkg/apply/scaffold"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// needsRouting is why the commands refuse a Model of two or more targets
// without routing: the server requires routing for one, and routing is set in a
// document.
const needsRouting = "a Model with two or more targets needs routing, which these flags do not set: " +
	"write it in a file (start from 'amctl model init') and run 'amctl apply'"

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
	Gateways    []string

	DisplayNameSet, DescriptionSet, ModelNameSet, VersionSet, TargetsSet, EndpointsSet bool
}

func modelWriteFlags(cmd *cobra.Command, o *ModelWriteOptions) {
	cmd.Flags().StringVar(&o.DisplayName, "display-name", "", "Human-readable name")
	cmd.Flags().StringVar(&o.Description, "description", "", "Description")
	cmd.Flags().StringVar(&o.ModelName, "model-name", "", "The name clients send in `model`; unique in the organization")
	cmd.Flags().StringVar(&o.Version, "version", "", "Version, such as v1.0")
	cmd.Flags().StringArrayVar(&o.Targets, "target", nil,
		"LLM provider and the model name it knows, as <provider>:<model>; repeatable, the first is the default. "+
			"A target the Model already has keeps its alias; one whose model name another target routes by gets one")
	cmd.Flags().StringSliceVar(&o.Endpoints, "endpoints", nil, "Model endpoints that serve the Model (default: the built-in openai)")
}

// completeModelWriteFlags completes the flags create and update share.
func completeModelWriteFlags(cmd *cobra.Command, f *cmdutil.Factory) {
	completeTargets(cmd, f)
	completeEndpoints(cmd, f)
}

func (o *ModelWriteOptions) markSet(cmd *cobra.Command) {
	ch := cmd.Flags().Changed
	o.DisplayNameSet, o.DescriptionSet, o.ModelNameSet = ch("display-name"), ch("description"), ch("model-name")
	o.VersionSet, o.TargetsSet, o.EndpointsSet = ch("version"), ch("target"), ch("endpoints")
}

// NewModelCreateCmd builds "model create".
func NewModelCreateCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ModelWriteOptions{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "create <name> --display-name <name> --target <provider>:<model>...",
		Short: "Create a Model",
		Long: "Create a Model. --model-name defaults to <name>. With --gateways the Model is also placed on " +
			"those gateways, in a second call; if that call fails the Model exists and is not deployed, so " +
			"retry with 'amctl model deploy'. A Model of two or more targets needs routing: write it in a file, " +
			"starting from 'amctl model init', and run 'amctl apply'.",
		Example: "  amctl model create chat --display-name Chat --target openai-main:gpt-4o-mini --gateways dev-gw",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.markSet(cmd)
			opts.Scope = f.Scope("", "")
			return runModelCreate(cmd.Context(), opts)
		},
	}
	modelWriteFlags(cmd, opts)
	completeModelWriteFlags(cmd, f)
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
			"field a module manages; its message says why. Routing stays as it is; change it with 'amctl apply'.",
		Example:           "  amctl model update chat --target openai-main:gpt-4o --version v1.1",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: nameCompletion(f, kindModel),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.markSet(cmd)
			opts.Scope = f.Scope("", "")
			return runModelUpdate(cmd.Context(), opts)
		},
	}
	modelWriteFlags(cmd, opts)
	completeModelWriteFlags(cmd, f)
	return cmd
}

// parseTargets reads --target values as <provider>:<model>, split at the first
// ':' (model names may hold ':' themselves).
func parseTargets(raw []string) ([]amsvc.ModelTarget, []string) {
	var out []amsvc.ModelTarget
	var v []string
	seen := map[[2]string]bool{}
	for _, r := range raw {
		provider, name, ok := strings.Cut(strings.TrimSpace(r), ":")
		if !ok || strings.TrimSpace(provider) == "" || strings.TrimSpace(name) == "" {
			v = append(v, fmt.Sprintf("--target %q must be <provider>:<model>", r))
			continue
		}
		t := amsvc.ModelTarget{Provider: strings.TrimSpace(provider), Name: strings.TrimSpace(name)}
		// The server refuses a provider and model pair given twice; the same model
		// name under another provider is a separate target.
		if seen[[2]string{t.Provider, t.Name}] {
			v = append(v, fmt.Sprintf("--target %s:%s is given more than once", t.Provider, t.Name))
			continue
		}
		seen[[2]string{t.Provider, t.Name}] = true
		out = append(out, t)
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
		if len(o.Targets) > 1 {
			v = append(v, needsRouting)
		}
	} else if noneSet(o.DisplayNameSet, o.DescriptionSet, o.ModelNameSet, o.VersionSet, o.TargetsSet, o.EndpointsSet) {
		v = append(v, "nothing to change: give at least one flag")
	}
	if o.TargetsSet && len(o.Targets) == 0 {
		v = append(v, "--target needs at least one value")
	}
	v = append(v, gatewayViolations(o.Gateways)...)
	if len(v) > 0 {
		return nil, cmdutil.FlagErrors(v)
	}
	return targets, nil
}

// applyModelFlags writes the given flags into spec, leaving its routing as it
// is. Two or more targets without routing are refused: the server requires
// routing for them, and the flags do not set it.
func applyModelFlags(o *ModelWriteOptions, spec *amsvc.ModelSpec, targets []amsvc.ModelTarget) error {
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
		spec.Targets = keepAliases(spec.Targets, targets, routingNames(spec.Routing))
	}
	if o.EndpointsSet {
		eps := splitList(o.Endpoints)
		spec.Endpoints = &eps
	}
	if len(spec.Targets) > 1 && spec.Routing == nil {
		return cmdutil.FlagErrorf("%s", needsRouting)
	}
	return nil
}

// keepAliases gives the new targets the aliases the kept routing may name: a
// target whose provider and model the Model already has keeps that target's
// alias, or its bare name when it had none, and a target whose model name is
// already used to route by gets an alias made from its provider and name, as
// `amctl model init` makes one. Kept targets claim their names first, so a new
// target never takes the bare name a kept one is routed by. A generated alias
// also avoids reserved, the names the routing refers to, so routing that names
// a removed target's alias is refused by the server rather than sent to a new
// target that happens to get the same alias.
func keepAliases(old, targets []amsvc.ModelTarget, reserved map[string]bool) []amsvc.ModelTarget {
	aliasOf := map[[2]string]string{}
	bare := map[[2]string]bool{}
	for _, t := range old {
		key := [2]string{t.Provider, t.Name}
		if t.Alias != nil && *t.Alias != "" {
			aliasOf[key] = *t.Alias
		} else {
			bare[key] = true
		}
	}
	out := make([]amsvc.ModelTarget, len(targets))
	done := make([]bool, len(targets))
	routed := map[string]bool{} // names the targets are routed by
	for i, t := range targets {
		key := [2]string{t.Provider, t.Name}
		if a, ok := aliasOf[key]; ok {
			t.Alias = &a
			routed[a] = true
			done[i] = true
		}
		out[i] = t
	}
	for i, t := range out {
		if !done[i] && bare[[2]string{t.Provider, t.Name}] && !routed[t.Name] {
			routed[t.Name] = true
			done[i] = true
		}
	}
	used := map[string]bool{}
	for _, t := range out {
		used[t.Name] = true
	}
	for a := range routed {
		used[a] = true
	}
	for a := range reserved {
		used[a] = true
	}
	for i := range out {
		if done[i] {
			continue
		}
		if routed[out[i].Name] {
			a := scaffold.TargetAlias(out[i].Provider, out[i].Name, used)
			out[i].Alias = &a
			routed[a] = true
			continue
		}
		routed[out[i].Name] = true
	}
	return out
}

// routingNames returns the target names routing refers to: every string value
// of a model, defaultModel or modelName key at any depth of its params, as the
// server reads them when it checks that each names a target.
func routingNames(r *amsvc.ModelRouting) map[string]bool {
	names := map[string]bool{}
	if r == nil || r.Params == nil {
		return names
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if k == "model" || k == "defaultModel" || k == "modelName" {
					if name, ok := val.(string); ok {
						names[name] = true
					}
				}
				walk(val)
			}
		case []any:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(map[string]any(*r.Params))
	return names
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
	if err := applyModelFlags(o, &doc.Spec, targets); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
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
	if err := applyModelFlags(o, &doc.Spec, targets); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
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
