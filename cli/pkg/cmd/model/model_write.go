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
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// routingNone removes a Model's routing on update.
const routingNone = "none"

// defaultRoutingVersion is the version --routing gets when it names none.
const defaultRoutingVersion = "v1"

// routingPolicies are offered by shell completion only: which routers a
// Model may name is the server's to say.
var routingPolicies = []string{string(amsvc.ModelRoundRobin), string(amsvc.ModelWeightedRoundRobin)}

// targetKeys are the keys of the provider=<p>,model=<m>[,alias=<a>] form of --target.
var targetKeys = []string{"provider", "model", "alias"}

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
	// RoutingParams is a JSON or YAML object, or @<file> holding one.
	RoutingParams string
	Gateways      []string

	DisplayNameSet, DescriptionSet, ModelNameSet, VersionSet, TargetsSet, EndpointsSet, RoutingSet, RoutingParamsSet bool
}

// modelInput is what the flags of a create or update parsed to.
type modelInput struct {
	targets []amsvc.ModelTarget
	// routingName and routingVersion are --routing split at '@'.
	routingName, routingVersion string
	// params is --routing-params decoded; nil when not given.
	params *map[string]interface{}
}

func modelWriteFlags(cmd *cobra.Command, o *ModelWriteOptions, create bool) {
	cmd.Flags().StringVar(&o.DisplayName, "display-name", "", "Human-readable name")
	cmd.Flags().StringVar(&o.Description, "description", "", "Description")
	cmd.Flags().StringVar(&o.ModelName, "model-name", "", "The name clients send in `model`; unique in the organization")
	cmd.Flags().StringVar(&o.Version, "version", "", "Version, such as v1.0")
	cmd.Flags().StringArrayVar(&o.Targets, "target", nil,
		"LLM provider and the model name it knows, as <provider>:<model> or provider=<p>,model=<m>[,alias=<a>]; "+
			"repeatable, the first is the default. An alias names the target in routing params")
	cmd.Flags().StringSliceVar(&o.Endpoints, "endpoints", nil, "Model endpoints that serve the Model (default: the built-in openai)")
	routingHelp := "Routing policy as <name>[@<version>] (version v1 when omitted), required with 2+ targets, " +
		"such as " + strings.Join(routingPolicies, " or ")
	if !create {
		routingHelp += "; none removes it"
	}
	cmd.Flags().StringVar(&o.Routing, "routing", "", routingHelp)
	paramsHelp := "Routing params as a JSON or YAML object, or @<file>; they name targets by alias or model name"
	if !create {
		paramsHelp += ". Replaces the current params; without it, re-giving the same policy keeps them"
	}
	cmd.Flags().StringVar(&o.RoutingParams, "routing-params", "", paramsHelp)
	_ = cmd.RegisterFlagCompletionFunc("routing", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return routingPolicies, cobra.ShellCompDirectiveNoFileComp
	})
}

func (o *ModelWriteOptions) markSet(cmd *cobra.Command) {
	ch := cmd.Flags().Changed
	o.DisplayNameSet, o.DescriptionSet, o.ModelNameSet = ch("display-name"), ch("description"), ch("model-name")
	o.VersionSet, o.TargetsSet, o.EndpointsSet, o.RoutingSet = ch("version"), ch("target"), ch("endpoints"), ch("routing")
	o.RoutingParamsSet = ch("routing-params")
}

// NewModelCreateCmd builds "model create".
func NewModelCreateCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ModelWriteOptions{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "create <name> --display-name <name> --target <provider>:<model>...",
		Short: "Create a Model",
		Long: "Create a Model. --model-name defaults to <name>. With --gateways the Model is also placed on " +
			"those gateways, in a second call; if that call fails the Model exists and is not deployed, so " +
			"retry with 'amctl model deploy'.\n\n" +
			"Two or more targets need --routing. Routing params name targets by alias, or by model name when " +
			"it is unique: model-weighted-round-robin takes {\"models\": [{\"model\": <alias>, \"weight\": <n>}, ...]} " +
			"and an optional \"suspendDuration\" in seconds.",
		Example: "  amctl model create chat --display-name Chat --target openai-main:gpt-4o-mini --gateways dev-gw\n\n" +
			"  # Weighted round robin over two targets that share a model name\n" +
			"  amctl model create chat --display-name Chat \\\n" +
			"    --target provider=openai-main,model=gpt-4o,alias=primary \\\n" +
			"    --target provider=azure-openai,model=gpt-4o,alias=azure \\\n" +
			"    --routing model-weighted-round-robin \\\n" +
			"    --routing-params '{\"models\": [{\"model\": \"primary\", \"weight\": 3}, {\"model\": \"azure\", \"weight\": 1}]}'",
		Args: cobra.ExactArgs(1),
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
			"field a module manages; its message says why. --routing-params replaces the routing params; " +
			"re-giving the current policy without it keeps them, and --routing none removes routing.",
		Example: "  amctl model update chat --target openai-main:gpt-4o --target anthropic-main:claude-sonnet --routing model-round-robin\n" +
			"  amctl model update chat --routing-params @weights.yaml",
		Args: cobra.ExactArgs(1),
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

// parseTargets reads --target values in either form: provider=<p>,model=<m>
// [,alias=<a>], or <provider>:<model> split at the first ':' (model names may
// hold ':' themselves).
func parseTargets(raw []string) ([]amsvc.ModelTarget, []string) {
	var out []amsvc.ModelTarget
	var v []string
	for _, r := range raw {
		t, msg := parseTarget(strings.TrimSpace(r))
		if msg != "" {
			v = append(v, msg)
			continue
		}
		out = append(out, t)
	}
	return out, v
}

// isKeyedTarget reports whether r is the provider=…,model=… form: it starts
// with one of the target keys and '='.
func isKeyedTarget(r string) bool {
	key, _, ok := strings.Cut(r, "=")
	return ok && slices.Contains(targetKeys, strings.TrimSpace(key))
}

func parseTarget(r string) (amsvc.ModelTarget, string) {
	if !isKeyedTarget(r) {
		provider, name, ok := strings.Cut(r, ":")
		if !ok || strings.TrimSpace(provider) == "" || strings.TrimSpace(name) == "" {
			return amsvc.ModelTarget{}, fmt.Sprintf("--target %q must be <provider>:<model> or provider=<p>,model=<m>[,alias=<a>]", r)
		}
		return amsvc.ModelTarget{Provider: strings.TrimSpace(provider), Name: strings.TrimSpace(name)}, ""
	}
	fields := map[string]string{}
	for _, part := range strings.Split(r, ",") {
		key, val, ok := strings.Cut(part, "=")
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		switch {
		case !ok || !slices.Contains(targetKeys, key):
			return amsvc.ModelTarget{}, fmt.Sprintf("--target %q: %q is not one of %s=<value>", r, part, strings.Join(targetKeys, ", "))
		case val == "":
			return amsvc.ModelTarget{}, fmt.Sprintf("--target %q: %s is empty", r, key)
		}
		if _, dup := fields[key]; dup {
			return amsvc.ModelTarget{}, fmt.Sprintf("--target %q gives %s twice", r, key)
		}
		fields[key] = val
	}
	if fields["provider"] == "" || fields["model"] == "" {
		return amsvc.ModelTarget{}, fmt.Sprintf("--target %q needs provider= and model=", r)
	}
	t := amsvc.ModelTarget{Provider: fields["provider"], Name: fields["model"]}
	if a := fields["alias"]; a != "" {
		t.Alias = &a
	}
	return t, ""
}

// parseRouting splits --routing at '@' into the policy name and version,
// defaulting the version to v1. Whether the server serves that router is its
// to say.
func parseRouting(raw string) (string, string, string) {
	name, version, hasVersion := strings.Cut(strings.TrimSpace(raw), "@")
	name, version = strings.TrimSpace(name), strings.TrimSpace(version)
	switch {
	case name == "":
		return "", "", fmt.Sprintf("--routing %q needs a policy name", raw)
	case hasVersion && version == "":
		return "", "", fmt.Sprintf("--routing %q has an empty version after '@'", raw)
	case !hasVersion:
		version = defaultRoutingVersion
	}
	return name, version, ""
}

// parseRoutingParams decodes --routing-params: an object written inline, or
// in the file named after '@', as JSON or YAML (JSON is YAML).
func parseRoutingParams(raw string) (map[string]interface{}, string) {
	src := []byte(raw)
	if path, ok := strings.CutPrefix(strings.TrimSpace(raw), "@"); ok {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Sprintf("--routing-params: read %s: %v", path, err)
		}
		src = data
	}
	var v any
	if err := yaml.Unmarshal(src, &v); err != nil {
		return nil, fmt.Sprintf("--routing-params is not valid JSON or YAML: %v", err)
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, "--routing-params must be an object, such as {\"models\": [{\"model\": \"primary\", \"weight\": 1}]}"
	}
	return m, ""
}

func validateModelWrite(o *ModelWriteOptions, create bool) (modelInput, error) {
	var v []string
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return modelInput{}, err
	}
	var in modelInput
	var tv []string
	in.targets, tv = parseTargets(o.Targets)
	v = append(v, tv...)
	if create {
		if strings.TrimSpace(o.DisplayName) == "" {
			v = append(v, "--display-name is required")
		}
		if len(o.Targets) == 0 {
			v = append(v, "at least one --target is required")
		}
	} else if noneSet(o.DisplayNameSet, o.DescriptionSet, o.ModelNameSet, o.VersionSet, o.TargetsSet, o.EndpointsSet, o.RoutingSet, o.RoutingParamsSet) {
		v = append(v, "nothing to change: give at least one flag")
	}
	if o.TargetsSet && len(o.Targets) == 0 {
		v = append(v, "--target needs at least one value")
	}
	removing := o.RoutingSet && strings.TrimSpace(o.Routing) == routingNone
	switch {
	case removing && o.RoutingParamsSet:
		v = append(v, "--routing-params cannot be given with --routing none")
	case o.RoutingSet && !removing:
		var msg string
		if in.routingName, in.routingVersion, msg = parseRouting(o.Routing); msg != "" {
			v = append(v, msg)
		}
	case create && o.RoutingParamsSet:
		v = append(v, "--routing-params needs --routing")
	}
	if o.RoutingParamsSet && !removing {
		params, msg := parseRoutingParams(o.RoutingParams)
		if msg != "" {
			v = append(v, msg)
		} else {
			in.params = &params
		}
	}
	v = append(v, gatewayViolations(o.Gateways)...)
	if len(v) > 0 {
		return modelInput{}, cmdutil.FlagErrors(v)
	}
	return in, nil
}

// applyModelFlags writes the given flags into spec. --routing-params without
// --routing replaces the params of the routing the Model has; without any
// routing it is refused, since params belong to a policy.
func applyModelFlags(o *ModelWriteOptions, spec *amsvc.ModelSpec, in modelInput) error {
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
		spec.Targets = in.targets
	}
	if o.EndpointsSet {
		eps := splitList(o.Endpoints)
		spec.Endpoints = &eps
	}
	switch {
	case o.RoutingSet && in.routingName == "":
		spec.Routing = nil
	case o.RoutingSet:
		r := &amsvc.ModelRouting{}
		if spec.Routing != nil && string(spec.Routing.Policy.Name) == in.routingName {
			r.Params = spec.Routing.Params
		}
		r.Policy.Name = amsvc.ModelRoutingPolicyName(in.routingName)
		r.Policy.Version = amsvc.ModelRoutingPolicyVersion(in.routingVersion)
		spec.Routing = r
	case in.params != nil && spec.Routing == nil:
		return cmdutil.FlagErrorf("--routing-params needs --routing: the Model has no routing policy")
	}
	if in.params != nil {
		spec.Routing.Params = in.params
	}
	return nil
}

func runModelCreate(ctx context.Context, o *ModelWriteOptions) error {
	in, err := validateModelWrite(o, true)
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
	if err := applyModelFlags(o, &doc.Spec, in); err != nil {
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
	in, err := validateModelWrite(o, false)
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
	if err := applyModelFlags(o, &doc.Spec, in); err != nil {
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
