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
	"strings"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
	"github.com/wso2/agent-manager/cli/pkg/tableprinter"
)

// ModelListOptions carries `model list`'s dependencies and filters.
type ModelListOptions struct {
	IO       *iostreams.IOStreams
	Client   clientFn
	Scope    render.Scope
	Provider string
	Endpoint string
	Page     cmdutil.Page
}

// NewModelListCmd builds "model list".
func NewModelListCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &ModelListOptions{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the Models in your organization",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.Scope = f.Scope("", "")
			return runModelList(cmd.Context(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.Provider, "provider", "", "Only the Models with a target on this LLM provider")
	_ = cmd.RegisterFlagCompletionFunc("provider", func(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return cmdutil.CompleteLLMProviders(cmd, f), cobra.ShellCompDirectiveNoFileComp
	})
	cmd.Flags().StringVar(&opts.Endpoint, "endpoint", "", "Only the Models that name this model endpoint")
	cmdutil.AddPageFlags(cmd, &opts.Page)
	return cmd
}

func runModelList(ctx context.Context, o *ModelListOptions) error {
	if err := o.Page.Validate(); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	client, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	limit, offset := o.Page.Query()
	params := &amsvc.ListModelsParams{Limit: limit, Offset: offset}
	if o.Provider != "" {
		params.Provider = &o.Provider
	}
	if o.Endpoint != "" {
		params.Endpoint = &o.Endpoint
	}
	resp, err := client.ListModelsWithResponse(ctx, params)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if resp.JSON200 == nil {
		return render.Error(o.IO, o.Scope, serverError(resp.HTTPResponse, resp.Body, cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON500)))
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, resp.JSON200)
	}
	if len(resp.JSON200.List) == 0 {
		return render.EmptyList(o.IO, "No Models found.")
	}
	cs := o.IO.ColorScheme()
	tp := tableprinter.New(o.IO, "id", "model name", "targets", "endpoints", "managed by", "created")
	for _, m := range resp.JSON200.List {
		tp.AddField(m.Metadata.Name, tableprinter.WithColor(cs.Bold))
		tp.AddField(m.Spec.ModelName)
		tp.AddField(targetsText(m.Spec.Targets))
		tp.AddField(strings.Join(endpointsOf(m.Spec), ","))
		var managed string
		if m.Status != nil {
			managed = managedLine(m.Status.Managed)
		}
		tp.AddField(managed)
		tp.AddField(cmdutil.DateOf(m.Metadata.CreationTimestamp), tableprinter.WithColor(cs.Gray))
		tp.EndRow()
	}
	if err := tp.Render(); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	cmdutil.PrintMore(o.IO, o.Page, len(resp.JSON200.List), &resp.JSON200.Pagination)
	return nil
}

// targetsText renders targets as provider:name, the --target form.
func targetsText(ts []amsvc.ModelTarget) string {
	parts := make([]string, 0, len(ts))
	for _, t := range ts {
		parts = append(parts, t.Provider+":"+t.Name)
	}
	return strings.Join(parts, ",")
}

// endpointsOf is the Model's endpoints; none means the built-in openai.
func endpointsOf(s amsvc.ModelSpec) []string {
	if s.Endpoints == nil || len(*s.Endpoints) == 0 {
		return []string{"openai"}
	}
	return *s.Endpoints
}

// NameOptions carries the dependencies of a command that takes one name.
type NameOptions struct {
	IO     *iostreams.IOStreams
	Client clientFn
	Scope  render.Scope
	Name   string
}

// ModelShowResult is the --json payload of `model show`.
type ModelShowResult struct {
	Model         *amsvc.ModelDocument      `json:"model"`
	GatewayConfig *amsvc.ModelGatewayConfig `json:"gatewayConfig,omitempty"`
	Gateways      []GatewayState            `json:"gateways"`
	// Warning says why the gateway part is missing (the AI Gateway is off).
	Warning string `json:"warning,omitempty"`
}

// NewModelShowCmd builds "model show".
func NewModelShowCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &NameOptions{IO: f.IOStreams, Client: f.AIGateway}
	return &cobra.Command{
		Use:               "show <name>",
		Short:             "Show a Model and where it is deployed",
		Example:           "  amctl model show chat-standard",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: nameCompletion(f, kindModel),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Name = args[0]
			return runModelShow(cmd.Context(), opts)
		},
	}
}

func runModelShow(ctx context.Context, o *NameOptions) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	m, err := c.GetModelWithResponse(ctx, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if m.JSON200 == nil {
		return render.Error(o.IO, o.Scope, serverError(m.HTTPResponse, m.Body, cmdutil.FirstNonNil(m.JSON401, m.JSON404, m.JSON500)))
	}
	res := ModelShowResult{Model: m.JSON200, Gateways: []GatewayState{}}
	gc, err := c.GetModelGatewayConfigWithResponse(ctx, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if gc.JSON200 == nil {
		e := serverError(gc.HTTPResponse, gc.Body, cmdutil.FirstNonNil(gc.JSON401, gc.JSON403, gc.JSON404, gc.JSON500))
		if !isFeatureOff(e) {
			return render.Error(o.IO, o.Scope, e)
		}
		res.Warning = gatewayOff
	} else {
		res.GatewayConfig = gc.JSON200
		res.Gateways = gatewayStates(gc.JSON200.Gateways, gc.JSON200.Deployments)
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, res)
	}
	if err := printModel(o.IO, res); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	return nil
}

func printModel(ios *iostreams.IOStreams, r ModelShowResult) error {
	w, cs := ios.Out, ios.ColorScheme()
	m := r.Model
	fmt.Fprintf(w, "name:          %s\n", cs.Bold(m.Metadata.Name))
	fmt.Fprintf(w, "display name:  %s\n", m.Spec.DisplayName)
	if d := deref(m.Spec.Description); d != "" {
		fmt.Fprintf(w, "description:   %s\n", d)
	}
	fmt.Fprintf(w, "model name:    %s\n", m.Spec.ModelName)
	fmt.Fprintf(w, "version:       %s\n", m.Spec.Version)
	fmt.Fprintf(w, "endpoints:     %s\n", strings.Join(endpointsOf(m.Spec), ", "))
	for i, t := range m.Spec.Targets {
		label := "targets:       "
		if i > 0 {
			label = "               "
		}
		alias := ""
		if a := deref(t.Alias); a != "" {
			alias = " (alias " + a + ")"
		}
		fmt.Fprintf(w, "%s%s:%s%s\n", label, t.Provider, t.Name, alias)
	}
	if m.Spec.Routing != nil {
		fmt.Fprintf(w, "routing:       %s %s\n", m.Spec.Routing.Policy.Name, m.Spec.Routing.Policy.Version)
	}
	if m.Status != nil {
		if by := managedLine(m.Status.Managed); by != "" {
			fmt.Fprintf(w, "managed by:    %s (editable: %s)\n", by, editable(m.Status.Managed))
		}
	}
	if gc := r.GatewayConfig; gc != nil {
		fmt.Fprintf(w, "policies:      %d (+%d on fault)\n", lenOf(gc.Policies), lenOf(gc.FaultPolicies))
	}
	fmt.Fprintf(w, "created:       %s\n", cs.Gray(cmdutil.DateOf(m.Metadata.CreationTimestamp)))
	if r.Warning != "" {
		fmt.Fprintf(ios.ErrOut, "! %s\n", r.Warning)
		return nil
	}
	return printGateways(ios, r.Gateways)
}

func lenOf[T any](s *[]T) int {
	if s == nil {
		return 0
	}
	return len(*s)
}
