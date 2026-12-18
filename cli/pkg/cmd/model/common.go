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

// Package model holds the `amctl model` and `amctl model-endpoint` command
// groups. A Model is the name clients send in `model`, served by LLM provider
// targets through model endpoints; both are org-level, and the server takes
// the org from the token, so --org is ignored.
package model

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/prompter"
	"github.com/wso2/agent-manager/cli/pkg/tableprinter"
)

const (
	apiVersion = "ai-control-plane.choreolabs.com/v1"
	// defaultVersion is the version the console gives a new Model or endpoint.
	defaultVersion = "v1.0"
	// gatewayNameMaxLen mirrors the spec's maxLength on a gateway name.
	gatewayNameMaxLen = 64
	gatewayOff        = "AI Gateway is disabled; gateway placement and deployment status are unavailable"
	statusNotDeployed = "NOT DEPLOYED"
)

// clientFn is how every command gets its API client, the factory's AIGateway.
type clientFn = func(context.Context) (*amsvc.ClientWithResponses, error)

// transport wraps an error from the HTTP round trip itself.
func transport(err error) error { return clierr.Newf(clierr.Transport, "%v", err) }

// serverError maps an error response to a CLIError. When the generated client
// decoded no typed body (the spec does not list every status the server
// sends, such as 409 AGENT_MANAGED_KEY on key rotate and revoke), the raw body
// is read as the API's error body, so the server's code and message still
// come through unchanged.
func serverError(resp *http.Response, raw []byte, typed *amsvc.ErrorResponse) clierr.CLIError {
	if typed == nil && len(raw) > 0 {
		var body amsvc.ErrorResponse
		if json.Unmarshal(raw, &body) == nil && body.Code != "" {
			typed = &body
		}
	}
	return cmdutil.ErrorFromServer(resp, typed)
}

// gatewayViolation returns why value cannot be a gateway handle, or "". A
// UUID is refused with a pointer to `amctl gateway list`; whether the handle
// exists is the server's to say. It mirrors `llm-provider deploy`.
func gatewayViolation(value string) string {
	trimmed := strings.TrimSpace(value)
	switch {
	case trimmed == "":
		return "--gateways must not contain a blank value"
	case uuid.Validate(trimmed) == nil:
		return fmt.Sprintf("--gateways value %q is a UUID; pass the gateway's name, as 'amctl gateway list' shows it", trimmed)
	case strings.Contains(trimmed, "/"):
		return fmt.Sprintf("--gateways value %q must not contain '/'", trimmed)
	case strings.ContainsFunc(trimmed, unicode.IsSpace):
		return fmt.Sprintf("--gateways value %q must not contain whitespace", trimmed)
	case len(trimmed) > gatewayNameMaxLen:
		return fmt.Sprintf("--gateways value %q is longer than a gateway name can be (at most %d characters)", trimmed, gatewayNameMaxLen)
	}
	return ""
}

// gatewayViolations collects the --gateways problems, each message once.
func gatewayViolations(gateways []string) []string {
	var v []string
	for _, g := range gateways {
		if msg := gatewayViolation(g); msg != "" && !slices.Contains(v, msg) {
			v = append(v, msg)
		}
	}
	return v
}

// gatewayHandles returns the --gateways values trimmed and without repeats:
// the server refuses a list that names a gateway twice.
func gatewayHandles(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, g := range raw {
		if t := strings.TrimSpace(g); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// splitList trims a comma flag's values and drops blanks and repeats.
func splitList(raw []string) []string { return gatewayHandles(raw) }

// completeGateways offers gateway names for --gateways.
func completeGateways(cmd *cobra.Command, f *cmdutil.Factory) {
	_ = cmd.RegisterFlagCompletionFunc("gateways", func(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return cmdutil.CompleteGateways(cmd, f), cobra.ShellCompDirectiveNoFileComp
	})
}

// nameCompletion completes the one name argument of a command on k: Model or
// model endpoint handles.
func nameCompletion(f *cmdutil.Factory, k kind) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		if k == kindEndpoint {
			return cmdutil.CompleteModelEndpoints(cmd, f), cobra.ShellCompDirectiveNoFileComp
		}
		return cmdutil.CompleteModels(cmd, f), cobra.ShellCompDirectiveNoFileComp
	}
}

// completeEndpoints completes --endpoints with model endpoint handles.
func completeEndpoints(cmd *cobra.Command, f *cmdutil.Factory) {
	_ = cmd.RegisterFlagCompletionFunc("endpoints", func(cmd *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return cmdutil.CompleteModelEndpoints(cmd, f), cobra.ShellCompDirectiveNoFileComp
	})
}

// completeTargets completes the provider part of --target as "<provider>:",
// leaving the model name, which only the provider knows, to the user.
func completeTargets(cmd *cobra.Command, f *cmdutil.Factory) {
	_ = cmd.RegisterFlagCompletionFunc("target", func(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if strings.Contains(toComplete, ":") {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		providers := cmdutil.CompleteLLMProviders(cmd, f)
		out := make([]string, 0, len(providers))
		for _, p := range providers {
			out = append(out, p+":")
		}
		return out, cobra.ShellCompDirectiveNoSpace | cobra.ShellCompDirectiveNoFileComp
	})
}

// confirmDeletion asks the user to type name, unless --yes. Without a
// terminal it refuses, so a script cannot delete by accident.
func confirmDeletion(ios *iostreams.IOStreams, p prompter.Prompter, yes bool, name string) error {
	if yes {
		return nil
	}
	if !ios.CanPrompt() {
		return clierr.New(clierr.ConfirmationRequired, "deletion requires --yes when stdin is not a terminal")
	}
	if err := p.ConfirmDeletion(name); err != nil {
		return clierr.Newf(clierr.ConfirmationRequired, "%v", err)
	}
	return nil
}

// confirm asks a yes/no question, unless --yes; what names the operation for
// the non-terminal refusal.
func confirm(ios *iostreams.IOStreams, p prompter.Prompter, yes bool, what, question string) error {
	if yes {
		return nil
	}
	if !ios.CanPrompt() {
		return clierr.Newf(clierr.ConfirmationRequired, "%s requires --yes when stdin is not a terminal", what)
	}
	ok, err := p.Confirm(question)
	if err != nil {
		return clierr.Newf(clierr.ConfirmationRequired, "%v", err)
	}
	if !ok {
		return clierr.Newf(clierr.ConfirmationRequired, "%s cancelled", what)
	}
	return nil
}

// GatewayState is one gateway a Model or endpoint is placed on, and how its
// deployment stands there.
type GatewayState struct {
	Gateway string `json:"gateway"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

// gatewayStates lists every placed gateway with its deployment status; a
// placed gateway with no deployment record yet is NOT DEPLOYED. The gateway
// config names both by handle.
func gatewayStates(placed *[]string, deps *[]amsvc.DeploymentSummary) []GatewayState {
	byName := map[string]amsvc.DeploymentSummary{}
	if deps != nil {
		for _, d := range *deps {
			byName[d.GatewayName] = d
		}
	}
	out := []GatewayState{}
	if placed == nil {
		return out
	}
	for _, g := range *placed {
		st := GatewayState{Gateway: g, Status: statusNotDeployed}
		if d, ok := byName[g]; ok {
			st.Status, st.Reason = string(d.Status), deref(d.Reason)
		}
		out = append(out, st)
	}
	return out
}

// printGateways prints the placement table, or "none".
func printGateways(ios *iostreams.IOStreams, states []GatewayState) error {
	if len(states) == 0 {
		fmt.Fprintln(ios.Out, "gateways:      none")
		return nil
	}
	fmt.Fprintln(ios.Out)
	tp := tableprinter.New(ios, "GATEWAY", "STATUS", "DETAIL")
	for _, g := range states {
		tp.AddField(g.Gateway)
		tp.AddField(g.Status)
		tp.AddField(g.Reason)
		tp.EndRow()
	}
	return tp.Render()
}

// printWarnings lists the gateways a placement could not be applied to; the
// settings are saved even so.
func printWarnings(ios *iostreams.IOStreams, warnings *[]string) {
	if warnings == nil {
		return
	}
	cs := ios.StderrColorScheme()
	for _, w := range *warnings {
		fmt.Fprintf(ios.ErrOut, "%s %s\n", cs.Yellow("!"), w)
	}
}

// managedLine says which module manages a resource, or "" when none does.
func managedLine(m *amsvc.ManagedStatus) string {
	if m == nil {
		return ""
	}
	by := m.ManagerDisplayName
	if by == "" {
		by = m.Manager
	}
	if m.SourceLabel != "" {
		by += " (" + m.SourceLabel + ")"
	}
	return by
}

// isFeatureOff reports whether err is the 501 of a module that is off.
func isFeatureOff(err clierr.CLIError) bool { return err.Code == clierr.FeatureUnavailable }

// deref is s, or "" when nil.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// editable lists a managed resource's editable fields, or "none".
func editable(m *amsvc.ManagedStatus) string {
	if len(m.EditableFields) == 0 {
		return "none"
	}
	return strings.Join(m.EditableFields, ", ")
}

// noneSet reports whether no flag of an update was given.
func noneSet(set ...bool) bool { return !slices.Contains(set, true) }
