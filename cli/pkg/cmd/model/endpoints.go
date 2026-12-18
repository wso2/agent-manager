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
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
	"github.com/wso2/agent-manager/cli/pkg/tableprinter"
)

// inboundFormats are the wire formats an endpoint accepts.
var inboundFormats = []string{string(amsvc.ModelEndpointSpecInboundFormatOpenai), string(amsvc.ModelEndpointSpecInboundFormatAnthropic), string(amsvc.ModelEndpointSpecInboundFormatGemini)}

// NewEndpointListCmd builds "model-endpoint list".
func NewEndpointListCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &EndpointListOptions{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the model endpoints in your organization",
		Long:  "List the model endpoints in your organization; the built-in openai endpoint comes first.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.Scope = f.Scope("", "")
			return runEndpointList(cmd.Context(), opts)
		},
	}
	cmdutil.AddPageFlags(cmd, &opts.Page)
	return cmd
}

// EndpointListOptions carries `model-endpoint list`.
type EndpointListOptions struct {
	IO     *iostreams.IOStreams
	Client clientFn
	Scope  render.Scope
	Page   cmdutil.Page
}

func runEndpointList(ctx context.Context, o *EndpointListOptions) error {
	if err := o.Page.Validate(); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	limit, offset := o.Page.Query()
	resp, err := c.ListModelEndpointsWithResponse(ctx, &amsvc.ListModelEndpointsParams{Limit: limit, Offset: offset})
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
		return render.EmptyList(o.IO, "No model endpoints found.")
	}
	cs := o.IO.ColorScheme()
	tp := tableprinter.New(o.IO, "id", "context", "format", "models", "managed by")
	for _, e := range resp.JSON200.List {
		name := e.Metadata.Name
		models, managed := "", ""
		if st := e.Status; st != nil {
			if st.BuiltIn != nil && *st.BuiltIn {
				name += " (built-in)"
			}
			if st.ModelCount != nil {
				models = strconv.Itoa(int(*st.ModelCount))
			}
			managed = managedLine(st.Managed)
		}
		tp.AddField(name, tableprinter.WithColor(cs.Bold))
		tp.AddField(e.Spec.Context)
		tp.AddField(formatOf(e.Spec))
		tp.AddField(models)
		tp.AddField(managed)
		tp.EndRow()
	}
	if err := tp.Render(); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	cmdutil.PrintMore(o.IO, o.Page, len(resp.JSON200.List), &resp.JSON200.Pagination)
	return nil
}

// formatOf is the endpoint's inbound format; openai when unset.
func formatOf(s amsvc.ModelEndpointSpec) string {
	if s.InboundFormat == nil {
		return string(amsvc.ModelEndpointSpecInboundFormatOpenai)
	}
	return string(*s.InboundFormat)
}

// EndpointShowResult is the --json payload of `model-endpoint show`.
type EndpointShowResult struct {
	Endpoint      *amsvc.ModelEndpointDocument      `json:"endpoint"`
	GatewayConfig *amsvc.ModelEndpointGatewayConfig `json:"gatewayConfig,omitempty"`
	Gateways      []GatewayState                    `json:"gateways"`
	Warning       string                            `json:"warning,omitempty"`
}

// NewEndpointShowCmd builds "model-endpoint show".
func NewEndpointShowCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &NameOptions{IO: f.IOStreams, Client: f.AIGateway}
	return &cobra.Command{
		Use:               "show <name>",
		Short:             "Show a model endpoint, where clients call it, and where it is deployed",
		Example:           "  amctl model-endpoint show openai",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: nameCompletion(f, kindEndpoint),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Scope = f.Scope("", "")
			opts.Name = args[0]
			return runEndpointShow(cmd.Context(), opts)
		},
	}
}

func runEndpointShow(ctx context.Context, o *NameOptions) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	e, err := c.GetModelEndpointWithResponse(ctx, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if e.JSON200 == nil {
		return render.Error(o.IO, o.Scope, serverError(e.HTTPResponse, e.Body, cmdutil.FirstNonNil(e.JSON401, e.JSON404, e.JSON500)))
	}
	res := EndpointShowResult{Endpoint: e.JSON200, Gateways: []GatewayState{}}
	gc, err := c.GetModelEndpointGatewayConfigWithResponse(ctx, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if gc.JSON200 == nil {
		ce := serverError(gc.HTTPResponse, gc.Body, cmdutil.FirstNonNil(gc.JSON401, gc.JSON403, gc.JSON404, gc.JSON500))
		if !isFeatureOff(ce) {
			return render.Error(o.IO, o.Scope, ce)
		}
		res.Warning = gatewayOff
	} else {
		res.GatewayConfig = gc.JSON200
		res.Gateways = gatewayStates(gc.JSON200.Gateways, gc.JSON200.Deployments)
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, res)
	}
	if err := printEndpoint(o.IO, res); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	return nil
}

func printEndpoint(ios *iostreams.IOStreams, r EndpointShowResult) error {
	w, cs := ios.Out, ios.ColorScheme()
	e := r.Endpoint
	name := cs.Bold(e.Metadata.Name)
	if st := e.Status; st != nil && st.BuiltIn != nil && *st.BuiltIn {
		name += " (built-in)"
	}
	fmt.Fprintf(w, "name:          %s\n", name)
	fmt.Fprintf(w, "display name:  %s\n", e.Spec.DisplayName)
	if d := deref(e.Spec.Description); d != "" {
		fmt.Fprintf(w, "description:   %s\n", d)
	}
	fmt.Fprintf(w, "context:       %s\n", e.Spec.Context)
	fmt.Fprintf(w, "format:        %s\n", formatOf(e.Spec))
	fmt.Fprintf(w, "version:       %s\n", e.Spec.Version)
	if st := e.Status; st != nil {
		if st.ModelCount != nil {
			fmt.Fprintf(w, "models:        %d\n", *st.ModelCount)
		}
		if by := managedLine(st.Managed); by != "" {
			fmt.Fprintf(w, "managed by:    %s (editable: %s)\n", by, editable(st.Managed))
		}
	}
	if gc := r.GatewayConfig; gc != nil {
		if gc.Security != nil {
			fmt.Fprintf(w, "api key check: %s\n", cmdutil.YesNo(gc.Security.Enabled, true))
		}
		fmt.Fprintf(w, "transformers:  %d\n", lenOf(gc.Transformers))
		fmt.Fprintf(w, "policies:      %d\n", lenOf(gc.Policies))
		if gc.BaseUrls != nil {
			for i, b := range *gc.BaseUrls {
				label := "base urls:     "
				if i > 0 {
					label = "               "
				}
				gw := deref(b.GatewayName)
				if gw == "" {
					gw = b.GatewayId
				}
				fmt.Fprintf(w, "%s%s  (%s)\n", label, b.Url, gw)
			}
		}
	}
	fmt.Fprintf(w, "created:       %s\n", cs.Gray(cmdutil.DateOf(e.Metadata.CreationTimestamp)))
	if r.Warning != "" {
		fmt.Fprintf(ios.ErrOut, "! %s\n", r.Warning)
		return nil
	}
	return printGateways(ios, r.Gateways)
}

// EndpointWriteOptions carries `model-endpoint create` and `update`.
type EndpointWriteOptions struct {
	IO     *iostreams.IOStreams
	Client clientFn
	Scope  render.Scope

	Name          string
	DisplayName   string
	Description   string
	Context       string
	InboundFormat string
	Version       string
	Gateways      []string

	DisplayNameSet, DescriptionSet, ContextSet, InboundFormatSet, VersionSet bool
}

func endpointWriteFlags(cmd *cobra.Command, o *EndpointWriteOptions) {
	cmd.Flags().StringVar(&o.DisplayName, "display-name", "", "Human-readable name")
	cmd.Flags().StringVar(&o.Description, "description", "", "Description")
	cmd.Flags().StringVar(&o.Context, "context", "", "Base path clients call, such as /partners/v1; one per endpoint in the organization")
	cmd.Flags().StringVar(&o.InboundFormat, "inbound-format", "", "Wire format clients send: "+strings.Join(inboundFormats, ", ")+" (default openai)")
	cmd.Flags().StringVar(&o.Version, "version", "", "Version, such as v1.0")
	_ = cmd.RegisterFlagCompletionFunc("inbound-format", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return inboundFormats, cobra.ShellCompDirectiveNoFileComp
	})
}

func (o *EndpointWriteOptions) markSet(cmd *cobra.Command) {
	ch := cmd.Flags().Changed
	o.DisplayNameSet, o.DescriptionSet, o.ContextSet = ch("display-name"), ch("description"), ch("context")
	o.InboundFormatSet, o.VersionSet = ch("inbound-format"), ch("version")
}

// NewEndpointCreateCmd builds "model-endpoint create".
func NewEndpointCreateCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &EndpointWriteOptions{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "create <name> --display-name <name> --context <path>",
		Short: "Create a model endpoint",
		Long: "Create a model endpoint. Its security, transformers and policies are the AI Gateway's: an " +
			"openai-format endpoint gets the default transformers, and checks API keys until told otherwise. " +
			"With --gateways it is also placed on those gateways, in a second call; if that call fails it exists " +
			"and is not deployed, so retry with 'amctl model-endpoint deploy'.",
		Example: "  amctl model-endpoint create partners --display-name Partners --context /partners/v1 --gateways dev-gw",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.markSet(cmd)
			opts.Scope = f.Scope("", "")
			return runEndpointCreate(cmd.Context(), opts)
		},
	}
	endpointWriteFlags(cmd, opts)
	cmd.Flags().StringSliceVar(&opts.Gateways, "gateways", nil, "Gateways to place the endpoint on, as 'amctl gateway list' shows them")
	completeGateways(cmd, f)
	return cmd
}

// NewEndpointUpdateCmd builds "model-endpoint update".
func NewEndpointUpdateCmd(f *cmdutil.Factory) *cobra.Command {
	opts := &EndpointWriteOptions{IO: f.IOStreams, Client: f.AIGateway}
	cmd := &cobra.Command{
		Use:   "update <name>",
		Short: "Change a model endpoint",
		Long: "Change the fields given and keep the rest. The server refuses the built-in openai endpoint, a " +
			"change that would stop the endpoint serving a Model placed with it (MODEL_ENDPOINT_UNSERVABLE, " +
			"listing the Models), and a change to a field a module manages.",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: nameCompletion(f, kindEndpoint),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Name = args[0]
			opts.markSet(cmd)
			opts.Scope = f.Scope("", "")
			return runEndpointUpdate(cmd.Context(), opts)
		},
	}
	endpointWriteFlags(cmd, opts)
	return cmd
}

func validateEndpointWrite(o *EndpointWriteOptions, create bool) error {
	if err := cmdutil.ValidatePathParam("name", o.Name); err != nil {
		return err
	}
	var v []string
	if create {
		if strings.TrimSpace(o.DisplayName) == "" {
			v = append(v, "--display-name is required")
		}
		if o.Context == "" {
			v = append(v, "--context is required")
		}
	} else if noneSet(o.DisplayNameSet, o.DescriptionSet, o.ContextSet, o.InboundFormatSet, o.VersionSet) {
		v = append(v, "nothing to change: give at least one flag")
	}
	if o.Context != "" && !strings.HasPrefix(o.Context, "/") {
		v = append(v, "--context must start with '/'")
	}
	if o.InboundFormatSet && !slices.Contains(inboundFormats, o.InboundFormat) {
		v = append(v, fmt.Sprintf("--inbound-format must be one of: %s", strings.Join(inboundFormats, ", ")))
	}
	v = append(v, gatewayViolations(o.Gateways)...)
	if len(v) > 0 {
		return cmdutil.FlagErrors(v)
	}
	return nil
}

func applyEndpointFlags(o *EndpointWriteOptions, spec *amsvc.ModelEndpointSpec) {
	if o.DisplayNameSet {
		spec.DisplayName = o.DisplayName
	}
	if o.DescriptionSet {
		spec.Description = &o.Description
	}
	if o.ContextSet {
		spec.Context = o.Context
	}
	if o.InboundFormatSet {
		f := amsvc.ModelEndpointSpecInboundFormat(o.InboundFormat)
		spec.InboundFormat = &f
	}
	if o.VersionSet {
		spec.Version = o.Version
	}
}

// EndpointCreateResult is the JSON data of `model-endpoint create`.
type EndpointCreateResult struct {
	*amsvc.ModelEndpointDocument
	GatewayConfig *amsvc.ModelEndpointGatewayConfig `json:"gatewayConfig,omitempty"`
}

func runEndpointCreate(ctx context.Context, o *EndpointWriteOptions) error {
	if err := validateEndpointWrite(o, true); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	doc := amsvc.ModelEndpointDocument{
		ApiVersion: amsvc.ModelEndpointDocumentApiVersion(apiVersion),
		Kind:       amsvc.ModelEndpoint,
		Metadata:   amsvc.DocumentMetadata{Name: o.Name},
		Spec:       amsvc.ModelEndpointSpec{Version: defaultVersion},
	}
	o.DisplayNameSet, o.ContextSet = true, true
	applyEndpointFlags(o, &doc.Spec)
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	resp, err := c.CreateModelEndpointWithResponse(ctx, doc)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if resp.JSON201 == nil {
		return render.Error(o.IO, o.Scope, serverError(resp.HTTPResponse, resp.Body,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON409, resp.JSON500)))
	}
	res := EndpointCreateResult{ModelEndpointDocument: resp.JSON201}
	if handles := gatewayHandles(o.Gateways); len(handles) > 0 {
		// Only the placement is sent: the other settings take the server's
		// defaults (key check on, default transformers).
		saved, err := putEndpointPlacement(ctx, c, o.Name, amsvc.ModelEndpointGatewayConfig{Gateways: &handles})
		if err != nil {
			return render.Error(o.IO, o.Scope, notPlaced(kindEndpoint, o.Name, handles, err))
		}
		res.GatewayConfig = saved
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, res)
	}
	fmt.Fprintf(o.IO.ErrOut, "%s Created model endpoint %s at %s\n", o.IO.StderrColorScheme().SuccessIcon(), o.Name, resp.JSON201.Spec.Context)
	if res.GatewayConfig != nil {
		fmt.Fprintf(o.IO.ErrOut, "  Gateways: %s\n", strings.Join(*res.GatewayConfig.Gateways, ", "))
		printWarnings(o.IO, res.GatewayConfig.Warnings)
	}
	return nil
}

func runEndpointUpdate(ctx context.Context, o *EndpointWriteOptions) error {
	if err := validateEndpointWrite(o, false); err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	c, err := o.Client(ctx)
	if err != nil {
		return render.Error(o.IO, o.Scope, err)
	}
	got, err := c.GetModelEndpointWithResponse(ctx, o.Name)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if got.JSON200 == nil {
		return render.Error(o.IO, o.Scope, serverError(got.HTTPResponse, got.Body, cmdutil.FirstNonNil(got.JSON401, got.JSON404, got.JSON500)))
	}
	doc := *got.JSON200
	doc.Status = nil
	applyEndpointFlags(o, &doc.Spec)
	resp, err := c.UpdateModelEndpointWithResponse(ctx, o.Name, doc)
	if err != nil {
		return render.Error(o.IO, o.Scope, transport(err))
	}
	if resp.JSON200 == nil {
		return render.Error(o.IO, o.Scope, serverError(resp.HTTPResponse, resp.Body,
			cmdutil.FirstNonNil(resp.JSON400, resp.JSON401, resp.JSON404, cmdutil.ConflictError(resp.JSON409), resp.JSON500)))
	}
	if o.IO.JSON {
		return render.JSONSuccess(o.IO, o.Scope, resp.JSON200)
	}
	fmt.Fprintf(o.IO.ErrOut, "%s Updated model endpoint %s\n", o.IO.StderrColorScheme().SuccessIcon(), o.Name)
	return nil
}
