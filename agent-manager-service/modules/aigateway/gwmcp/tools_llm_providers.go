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

package gwmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

const (
	// guardrailPathAll applies a guardrail to every route and method, as the
	// console's agent and add-provider flows do. The provider's Guardrails tab
	// can also scope a guardrail to single routes, one path entry each; these
	// tools manage only the all-routes entry and leave route entries as they are.
	guardrailPathAll = "/*"
)

type addLLMProviderGuardrailsInput struct {
	ProviderID string           `json:"provider_id"`
	Guardrails []guardrailInput `json:"guardrails"`
}
type removeLLMProviderGuardrailInput struct {
	ProviderID string `json:"provider_id"`
	Name       string `json:"name"`
	Version    string `json:"version,omitempty"`
}
type addLLMProviderToCatalogInput struct {
	ProviderID string `json:"provider_id"`
}
type addLLMProviderToCatalogOutput struct {
	llmProviderItem
	Note string `json:"note"`
}
type getLLMProviderGuardrailsInput struct {
	ProviderID string `json:"provider_id"`
}
type getLLMProviderGuardrailsOutput struct {
	ProviderID string                  `json:"provider_id"`
	Guardrails []providerGuardrailItem `json:"guardrails"`
}
type listLLMGuardrailsInput struct {
	ProviderID string `json:"provider_id,omitempty"`
	Name       string `json:"name,omitempty"`
}
type guardrailInput struct {
	Name    string         `json:"name"`
	Version string         `json:"version"`
	Params  map[string]any `json:"params,omitempty"`
}

// llmProviderItem carries the provider's id (its handle) and no UUID: attach
// takes the handle only, so a UUID beside it would be copied there and fail.
type llmProviderItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Template string `json:"template"`
	// InCatalog is false for a provider taken out of the catalog, which agents
	// cannot be attached to.
	InCatalog bool `json:"in_catalog"`
}
type guardrailItem struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
	// ParamsSchema is the JSON schema of the guardrail's `params`. It is not
	// named parameters, which a model then sends in place of params.
	ParamsSchema map[string]any `json:"params_schema,omitempty"`
}
type listLLMGuardrailsOutput struct {
	Total      int             `json:"total"`
	Guardrails []guardrailItem `json:"guardrails"`
	// AvailabilityKnown is false when no gateway has reported its policies yet; the list is then the full catalog,
	// whether or not a gateway has each guardrail installed.
	AvailabilityKnown bool   `json:"availability_known"`
	Note              string `json:"note,omitempty"`
}

const guardrailAvailabilityUnknownNote = "No gateway has reported its policies yet, so these are all known guardrails and it is not known " +
	"which are installed. Availability is checked once a gateway reports."

type providerDeploymentItem struct {
	GatewayID string `json:"gateway_id"`
	Success   bool   `json:"success"`
	Error     string `json:"error,omitempty"`
}
type providerGuardrailItem struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// AllRoutes and Params describe the all-routes entry; Routes are the
	// single routes the console scoped the guardrail to, each with its params.
	AllRoutes bool                 `json:"all_routes"`
	Params    map[string]any       `json:"params,omitempty"`
	Routes    []guardrailRouteItem `json:"routes,omitempty"`
}
type guardrailRouteItem struct {
	Path    string         `json:"path"`
	Methods []string       `json:"methods"`
	Params  map[string]any `json:"params,omitempty"`
}
type setGuardrailsOutput struct {
	ProviderID  string                   `json:"provider_id"`
	Guardrails  []providerGuardrailItem  `json:"guardrails"`
	Deployments []providerDeploymentItem `json:"redeployments"`
	Note        string                   `json:"note"`
}

func guardrailSchema() map[string]any {
	return createSchema(map[string]any{
		"name":    stringProperty("Required. Guardrail policy name from list_llm_guardrails."),
		"version": stringProperty("Required. Guardrail policy version from list_llm_guardrails."),
		"params": map[string]any{
			"type": "object",
			"description": "Policy parameters, checked against the `params_schema` list_llm_guardrails returns for this guardrail when called with its name; most guardrails require some. " +
				"Never put a credential here (an API key, token, secret or password): such a parameter is refused, and a guardrail that needs one is set in the console.",
		},
	}, []string{"name", "version"})
}

func (t *Tools) registerLLMProviderTools(reg Registrar) {
	addTool(reg, toolDef{
		Name: "add_llm_provider_guardrails",
		Description: "Add guardrails to an existing LLM provider on all of its routes; they apply to every agent that uses it. " +
			"Adding a guardrail the provider already has, with the same name and version, updates its all-routes settings; " +
			"routes the guardrail was scoped to in the console are kept. A different version of a guardrail already on the provider is refused. " +
			"The provider is redeployed to the gateways it is already on so the change takes effect. " +
			"Call list_llm_guardrails for valid guardrails and get_llm_provider_guardrails to see the current ones.",
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Required. LLM provider id from list_llm_providers."),
			"guardrails":  arrayProperty("Required. Guardrails to add or replace.", guardrailSchema()),
		}, []string{"provider_id", "guardrails"}),
	}, gwaudit.LLMProviderUpdate, addLLMProviderGuardrails(t.LLMProviders), gwperm.LLMProviderGatewayUpdate)

	addTool(reg, toolDef{
		Name: "remove_llm_provider_guardrail",
		Description: "Remove a guardrail from an LLM provider's routes, by name. " +
			"Only the all-routes guardrail is removed: routes the guardrail was scoped to in the console are kept, and are removed in the console. " +
			"The provider is redeployed to the gateways it is already on so the change takes effect. " +
			"Call get_llm_provider_guardrails to see the provider's current guardrails.",
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Required. LLM provider id from list_llm_providers."),
			"name":        stringProperty("Required. Name of the guardrail to remove, as get_llm_provider_guardrails lists it."),
			"version":     stringProperty("Optional. Version of the guardrail to remove; required when the provider has more than one version of it."),
		}, []string{"provider_id", "name"}),
	}, gwaudit.LLMProviderUpdate, removeLLMProviderGuardrail(t.LLMProviders), gwperm.LLMProviderGatewayUpdate)

	addTool(reg, toolDef{
		Name: "add_llm_provider_to_catalog",
		Description: "Put an LLM provider back in the catalog, so agents can be attached to it again with attach_llm_provider_to_agent. " +
			"Its result shows `in_catalog`; a provider already in the catalog is left as it is. " +
			"Taking a provider out of the catalog is done in the console.",
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Required. LLM provider `id` from list_llm_providers."),
		}, []string{"provider_id"}),
	}, gwaudit.LLMProviderUpdate, addLLMProviderToCatalog(t.LLMProviders), gwperm.LLMProviderGatewayUpdate)

	addTool(reg, toolDef{
		Name: "get_llm_provider_guardrails",
		Description: "Get the guardrails an LLM provider enforces for every agent that uses it, each with its version and params. " +
			"`all_routes` is true for a guardrail on every route; `routes` are the single routes it was scoped to in the console. " +
			"Use the names it returns with remove_llm_provider_guardrail, or with add_llm_provider_guardrails to change a guardrail's params.",
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Required. LLM provider id from list_llm_providers."),
		}, []string{"provider_id"}),
	}, gwaudit.LLMProviderRead, getLLMProviderGuardrails(t.LLMProviders), gwperm.LLMProviderGatewayRead)

	addTool(reg, toolDef{
		Name: "list_llm_guardrails",
		Description: "List the guardrails the organization's gateways can enforce on LLM traffic, such as PII masking, word-count or content-length checks. " +
			"Without `name` it returns each guardrail's name, version and description. " +
			"Call it again with `name` to get that guardrail's `params_schema`, the JSON schema its `params` must match. " +
			"Use the results as `guardrails` in add_llm_provider_guardrails or attach_llm_provider_to_agent.",
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Optional. LLM provider id; limits the result to guardrails on the gateways that provider is deployed to."),
			"name":        stringProperty("Optional. A guardrail name from an earlier call; returns only that guardrail, with its parameter schema."),
		}, nil),
	}, gwaudit.LLMProviderRead, listLLMGuardrails(t.LLMProviders), gwperm.LLMProviderGatewayRead)
}

func addLLMProviderGuardrails(handler LLMProviderToolsetHandler) func(context.Context, addLLMProviderGuardrailsInput) (any, error) {
	return func(ctx context.Context, input addLLMProviderGuardrailsInput) (any, error) {
		const toolName = "add_llm_provider_guardrails"
		providerID := strings.TrimSpace(input.ProviderID)
		if providerID == "" {
			return nil, fmt.Errorf("provider_id is required. Call list_llm_providers to see valid providers")
		}
		if len(input.Guardrails) == 0 {
			return nil, fmt.Errorf("guardrails is required. Call list_llm_guardrails to see valid guardrails")
		}
		added, err := toModelGuardrails(input.Guardrails)
		if err != nil {
			return nil, err
		}
		if err := requireAvailableGuardrails(ctx, toolName, handler, modkit.OrgID(ctx), providerID, added); err != nil {
			return nil, err
		}
		return updateProviderGuardrails(ctx, toolName, handler, providerID, func(current []gwmodels.LLMPolicy) ([]gwmodels.LLMPolicy, error) {
			next := append([]gwmodels.LLMPolicy(nil), current...)
			for _, g := range added {
				if i := indexGuardrail(next, g.Name, g.Version); i >= 0 {
					// Same guardrail: update its all-routes settings and keep the
					// routes the console scoped it to.
					next[i] = withAllRoutesParams(next[i], g.Paths[0].Params)
					continue
				}
				for _, p := range next {
					if p.Name == g.Name {
						return nil, fmt.Errorf("%s: provider %q already has %s version %s. Add version %s to change its settings, or remove it first",
							toolName, providerID, g.Name, p.Version, p.Version)
					}
				}
				next = append(next, g)
			}
			return next, nil
		})
	}
}

func removeLLMProviderGuardrail(handler LLMProviderToolsetHandler) func(context.Context, removeLLMProviderGuardrailInput) (any, error) {
	return func(ctx context.Context, input removeLLMProviderGuardrailInput) (any, error) {
		const toolName = "remove_llm_provider_guardrail"
		providerID, name, version := strings.TrimSpace(input.ProviderID), strings.TrimSpace(input.Name), strings.TrimSpace(input.Version)
		if providerID == "" {
			return nil, fmt.Errorf("provider_id is required. Call list_llm_providers to see valid providers")
		}
		if name == "" {
			return nil, fmt.Errorf("name is required. Call get_llm_provider_guardrails to see the provider's guardrails")
		}
		return updateProviderGuardrails(ctx, toolName, handler, providerID, func(current []gwmodels.LLMPolicy) ([]gwmodels.LLMPolicy, error) {
			match := -1
			var versions []string
			for i, p := range current {
				if p.Name == name && (version == "" || p.Version == version) {
					match = i
					versions = append(versions, p.Version)
				}
			}
			switch {
			case match < 0 && version != "":
				return nil, fmt.Errorf("%s: provider %q has no guardrail %q at version %s. Call get_llm_provider_guardrails to see its guardrails", toolName, providerID, name, version)
			case match < 0:
				return nil, fmt.Errorf("%s: provider %q has no guardrail named %q. Call get_llm_provider_guardrails to see its guardrails", toolName, providerID, name)
			case len(versions) > 1:
				return nil, fmt.Errorf("%s: provider %q has versions %s of %q. Pass version to choose one", toolName, providerID, strings.Join(versions, ", "), name)
			}

			p := current[match]
			routes := routeScopedPaths(p.Paths)
			if len(p.Paths) > 0 && len(routes) == len(p.Paths) {
				return nil, fmt.Errorf("%s: %q on provider %q applies only to routes chosen in the console (%s). Remove it from those routes in the console",
					toolName, name, providerID, strings.Join(routeLabels(routes), ", "))
			}
			next := make([]gwmodels.LLMPolicy, 0, len(current))
			next = append(next, current[:match]...)
			if len(routes) > 0 {
				p.Paths = routes
				next = append(next, p)
			}
			return append(next, current[match+1:]...), nil
		})
	}
}

func getLLMProviderGuardrails(handler LLMProviderToolsetHandler) func(context.Context, getLLMProviderGuardrailsInput) (any, error) {
	return func(ctx context.Context, input getLLMProviderGuardrailsInput) (any, error) {
		const toolName = "get_llm_provider_guardrails"
		providerID := strings.TrimSpace(input.ProviderID)
		if providerID == "" {
			return nil, fmt.Errorf("provider_id is required. Call list_llm_providers to see valid providers")
		}
		provider, err := handler.GetLLMProvider(ctx, modkit.OrgID(ctx), providerID)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		if provider == nil {
			return nil, fmt.Errorf("%s: provider service returned an empty response", toolName)
		}
		return getLLMProviderGuardrailsOutput{
			ProviderID: provider.Configuration.Handle,
			Guardrails: toProviderGuardrailItems(provider.Configuration.Policies),
		}, nil
	}
}

func addLLMProviderToCatalog(handler LLMProviderToolsetHandler) func(context.Context, addLLMProviderToCatalogInput) (any, error) {
	return func(ctx context.Context, input addLLMProviderToCatalogInput) (any, error) {
		const toolName = "add_llm_provider_to_catalog"
		providerID := strings.TrimSpace(input.ProviderID)
		if providerID == "" {
			return nil, fmt.Errorf("provider_id is required. Call list_llm_providers to see valid providers")
		}
		provider, err := handler.AddLLMProviderToCatalog(ctx, modkit.OrgID(ctx), providerID)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		if provider == nil {
			return nil, fmt.Errorf("%s: provider service returned an empty response", toolName)
		}
		return addLLMProviderToCatalogOutput{
			llmProviderItem: toLLMProviderItem(provider),
			Note:            "The provider is in the catalog; agents can be attached to it with attach_llm_provider_to_agent.",
		}, nil
	}
}

// updateProviderGuardrails reads the provider's current guardrails, applies
// change, and saves the result, reporting the redeployments that carried it to
// the gateways.
func updateProviderGuardrails(
	ctx context.Context, toolName string, handler LLMProviderToolsetHandler, providerID string,
	change func([]gwmodels.LLMPolicy) ([]gwmodels.LLMPolicy, error),
) (any, error) {
	// change's own errors already name the tool and say what to do, so they go
	// back as they are; only service errors are wrapped.
	var next []gwmodels.LLMPolicy
	var changeErr error
	updated, results, err := handler.UpdateLLMProviderGuardrails(ctx, modkit.OrgID(ctx), providerID, func(current []gwmodels.LLMPolicy) ([]gwmodels.LLMPolicy, error) {
		next, changeErr = change(current)
		return next, changeErr
	})
	if changeErr != nil {
		return nil, changeErr
	}
	if err != nil {
		return nil, wrapToolError(toolName, err)
	}

	saved := next
	if updated != nil {
		saved = updated.Configuration.Policies
	}
	out := setGuardrailsOutput{ProviderID: providerID, Guardrails: toProviderGuardrailItems(saved), Deployments: []providerDeploymentItem{}}
	failed := 0
	for _, d := range results {
		out.Deployments = append(out.Deployments, providerDeploymentItem{GatewayID: d.GatewayID, Success: d.Success, Error: d.Error})
		if !d.Success {
			failed++
		}
	}
	switch {
	case len(results) == 0:
		out.Note = "Guardrails saved. The provider is not deployed to any gateway, so they take effect when it is deployed."
	case failed > 0:
		out.Note = fmt.Sprintf("Guardrails saved; %d of %d gateway redeployments failed, so those gateways still enforce the old guardrails. See redeployments for the errors.", failed, len(results))
	default:
		out.Note = "Guardrails saved and the provider redeployed; they now apply to every agent using it."
	}
	return out, nil
}

// indexGuardrail finds a policy by name and version, the pair the console keys
// guardrails by; -1 when the provider has none.
func indexGuardrail(policies []gwmodels.LLMPolicy, name, version string) int {
	for i, p := range policies {
		if p.Name == name && p.Version == version {
			return i
		}
	}
	return -1
}

func isAllRoutesPath(p gwmodels.LLMPolicyPath) bool {
	return p.Path == guardrailPathAll && (len(p.Methods) == 0 || slices.Contains(p.Methods, "*"))
}

// routeScopedPaths returns the paths the console scoped a guardrail to, leaving
// out the all-routes entry.
func routeScopedPaths(paths []gwmodels.LLMPolicyPath) []gwmodels.LLMPolicyPath {
	var routes []gwmodels.LLMPolicyPath
	for _, p := range paths {
		if !isAllRoutesPath(p) {
			routes = append(routes, p)
		}
	}
	return routes
}

// withAllRoutesParams sets the params of the policy's all-routes entry, adding
// that entry when the policy only had route entries, and keeps every route entry.
func withAllRoutesParams(p gwmodels.LLMPolicy, params map[string]any) gwmodels.LLMPolicy {
	paths := make([]gwmodels.LLMPolicyPath, 0, len(p.Paths)+1)
	found := false
	for _, path := range p.Paths {
		if isAllRoutesPath(path) {
			if found {
				continue
			}
			path.Params, found = params, true
		}
		paths = append(paths, path)
	}
	if !found {
		paths = append(paths, gwmodels.LLMPolicyPath{Path: guardrailPathAll, Methods: []string{"*"}, Params: params})
	}
	p.Paths = paths
	return p
}

func routeLabels(paths []gwmodels.LLMPolicyPath) []string {
	labels := make([]string, 0, len(paths))
	for _, p := range paths {
		labels = append(labels, strings.Join(p.Methods, ",")+" "+p.Path)
	}
	return labels
}

// toProviderGuardrailItems shows each guardrail with its full scope, so a
// guardrail the console scoped to single routes never reads as provider-wide.
// It is never nil, so an empty list is [] in JSON. A stored policy that is not
// a guardrail, such as cors saved through the REST API, is left out, as
// list_llm_guardrails leaves it out; it stays on the provider. Params are copied with
// credential-named values masked: the console can store a credential in a
// guardrail's params, and it must not reach the model.
func toProviderGuardrailItems(policies []gwmodels.LLMPolicy) []providerGuardrailItem {
	items := make([]providerGuardrailItem, 0, len(policies))
	for _, p := range policies {
		if !gwsvc.IsGuardrailPolicy(p.Name) {
			continue
		}
		g := providerGuardrailItem{Name: p.Name, Version: p.Version}
		for _, path := range p.Paths {
			if !isAllRoutesPath(path) {
				g.Routes = append(g.Routes, guardrailRouteItem{Path: path.Path, Methods: path.Methods, Params: redactCredentialParams(path.Params)})
			} else if !g.AllRoutes {
				g.AllRoutes, g.Params = true, redactCredentialParams(path.Params)
			}
		}
		items = append(items, g)
	}
	return items
}

func listLLMGuardrails(handler LLMProviderToolsetHandler) func(context.Context, listLLMGuardrailsInput) (any, error) {
	return func(ctx context.Context, input listLLMGuardrailsInput) (any, error) {
		resp, err := handler.ListLLMGuardrails(ctx, modkit.OrgID(ctx), strings.TrimSpace(input.ProviderID))
		if err != nil {
			return nil, wrapToolError("list_llm_guardrails", err)
		}
		var policies []gwmodels.PolicyCatalogItem
		known := resp == nil || resp.AvailabilityKnown
		note := ""
		if !known {
			note = guardrailAvailabilityUnknownNote
		}
		if resp != nil {
			for _, p := range resp.List {
				// The catalog also lists policies no gateway has installed; only
				// installed ones can be attached, unless no gateway has reported
				// yet and installed vs not is unknown.
				if !known || p.Status == gwmodels.PolicyCatalogStatusInstalled {
					policies = append(policies, p)
				}
			}
		}

		// One guardrail with its schema. The full list with every schema runs to
		// well over 100 KB, past what MCP clients pass to the model, so schemas
		// are only returned one at a time.
		if name := strings.TrimSpace(input.Name); name != "" {
			for _, p := range policies {
				if p.Name == name && gwsvc.IsGuardrailPolicy(p.Name) {
					item := guardrailItem{Name: p.Name, Version: p.Version, DisplayName: p.DisplayName, Description: p.Description, ParamsSchema: p.Parameters}
					return listLLMGuardrailsOutput{Total: 1, Guardrails: []guardrailItem{item}, AvailabilityKnown: known, Note: note}, nil
				}
			}
			return nil, fmt.Errorf("list_llm_guardrails: no guardrail named %q. Call list_llm_guardrails without name to see valid guardrails", name)
		}

		items := []guardrailItem{}
		for _, p := range policies {
			if !gwsvc.IsGuardrailPolicy(p.Name) {
				continue
			}
			items = append(items, guardrailItem{Name: p.Name, Version: p.Version, DisplayName: p.DisplayName, Description: p.Description})
		}
		return listLLMGuardrailsOutput{Total: len(items), Guardrails: items, AvailabilityKnown: known, Note: note}, nil
	}
}

func toLLMProviderItem(p *gwmodels.LLMProvider) llmProviderItem {
	return llmProviderItem{
		ID:        p.Configuration.Handle,
		Name:      p.Configuration.Name,
		Template:  p.TemplateHandle,
		InCatalog: p.InCatalog,
	}
}

func validateGuardrails(guardrails []guardrailInput) error {
	for i, g := range guardrails {
		if strings.TrimSpace(g.Name) == "" || strings.TrimSpace(g.Version) == "" {
			return fmt.Errorf("guardrails[%d]: name and version are required. Call list_llm_guardrails to see valid guardrails", i)
		}
		if path := credentialParam(g.Params, ""); path != "" {
			return fmt.Errorf("guardrails[%d] (%s): parameter %q looks like a credential, and a credential must not pass through an MCP tool call. "+
				"Set this guardrail in the console instead, where the value never reaches the model", i, strings.TrimSpace(g.Name), path)
		}
	}
	return nil
}

// requireAvailableGuardrails refuses, before anything is saved, a guardrail the
// gateways do not report, at the version given, and a gateway policy that is
// not a guardrail (jwt-auth, cors): either would otherwise be stored on the
// provider and pushed to its gateways. Guardrails are checked against what the
// provider's gateways report; a provider placed on no gateway yet is checked
// against the org's gateways, where it can be deployed. That choice is the
// service's, by placement: a provider whose gateways report no guardrails is
// not checked against the org's. If no gateway has reported its policies at
// all, installation is unknown and not checked: any catalog guardrail at a
// matching major version is accepted.
func requireAvailableGuardrails(
	ctx context.Context, toolName string, handler LLMProviderToolsetHandler, ouID, providerID string, guardrails []gwmodels.LLMPolicy,
) error {
	if len(guardrails) == 0 {
		return nil
	}
	if handler == nil {
		return fmt.Errorf("%s: guardrail lookup is not available", toolName)
	}
	resp, err := handler.ListLLMGuardrails(ctx, ouID, providerID)
	if err != nil {
		return wrapToolError(toolName, err)
	}
	// Availability is unknown because a gateway's manifest could not be read, not because none has reported:
	// accepting a guardrail then could add one that gateway lacks.
	if resp != nil && resp.ManifestReadFailed {
		return fmt.Errorf("%s: could not read the policies of every gateway of the provider, so the guardrails "+
			"cannot be checked. Try again shortly", toolName)
	}
	versions := map[string][]string{}
	schemas := map[string]map[string]any{}
	// Guardrails listed while no gateway has reported, but with no settings schema to check params against.
	unchecked := map[string]bool{}
	if resp != nil {
		// When no gateway has reported yet, installed vs not is unknown: a catalog guardrail is accepted whatever its
		// status, so a gateway that has not reported does not block the request. Its params must still be checked,
		// so one with no schema (a policy hub entry lists none) waits until a gateway reports it.
		for _, p := range resp.List {
			if !gwsvc.IsGuardrailPolicy(p.Name) {
				continue
			}
			if !resp.AvailabilityKnown && len(p.Parameters) == 0 {
				unchecked[p.Name] = true
				continue
			}
			if !resp.AvailabilityKnown || p.Status == gwmodels.PolicyCatalogStatusInstalled {
				versions[p.Name] = append(versions[p.Name], p.Version)
				schemas[p.Name+"@"+p.Version] = p.Parameters
			}
		}
	}
	for _, g := range guardrails {
		if !gwsvc.IsGuardrailPolicy(g.Name) {
			return fmt.Errorf("%s: %s is a gateway policy, not a guardrail. Call list_llm_guardrails to see valid guardrails", toolName, g.Name)
		}
		available := versions[g.Name]
		if len(available) == 0 && unchecked[g.Name] {
			return fmt.Errorf("%s: %s cannot be checked yet: no gateway of the provider has reported its policies, "+
				"and the policy hub gives no settings schema for it. Try again once a gateway has connected", toolName, g.Name)
		}
		if len(available) == 0 {
			return fmt.Errorf("%s: no guardrail named %q is available on the provider's gateways. "+
				"Call list_llm_guardrails with provider_id to see valid guardrails", toolName, g.Name)
		}
		i := slices.IndexFunc(available, func(v string) bool { return sameMajorVersion(v, g.Version) })
		if i < 0 {
			return fmt.Errorf("%s: %s version %s is not available on the provider's gateways; available: %s version %s",
				toolName, g.Name, g.Version, g.Name, strings.Join(available, ", "))
		}
		// The schema of the installed version of the same major the request matched.
		if err := validateGuardrailParams(schemas[g.Name+"@"+available[i]], g.Paths[0].Params); err != nil {
			return fmt.Errorf("%s: params of %s do not match its params_schema: %v. "+
				"Call list_llm_guardrails with name %q to see the schema", toolName, g.Name, err, g.Name)
		}
	}
	return nil
}

// validateGuardrailParams checks params against the guardrail's parameter
// schema, so a guardrail the gateway would refuse, or run with missing
// settings, is not saved and pushed to the provider's gateways. A guardrail
// with no schema, or one this validator cannot compile, is not checked here
// and is left to the gateway.
func validateGuardrailParams(schema map[string]any, params map[string]any) error {
	resolved := compileParamsSchema(schema)
	if resolved == nil {
		return nil
	}
	// params come from the tool's JSON arguments, so they hold the JSON types
	// the validator expects.
	return resolved.Validate(params)
}

// compileParamsSchema compiles a guardrail's parameter schema, or returns nil
// when there is none or this validator cannot compile it.
func compileParamsSchema(schema map[string]any) *jsonschema.Resolved {
	if len(schema) == 0 {
		return nil
	}
	var s jsonschema.Schema
	raw, err := json.Marshal(schema)
	if err != nil || json.Unmarshal(raw, &s) != nil {
		return nil
	}
	// The validator knows draft-07 and 2020-12, and the gateways' schemas name
	// no draft; one that names another is left to the gateway.
	if s.Schema != "" && !strings.Contains(s.Schema, "draft-07") && !strings.Contains(s.Schema, "2020-12") {
		return nil
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		return nil
	}
	return resolved
}

// sameMajorVersion reports whether two policy versions share a major version: "v1", "v1.0.2" and "1.3.0" all do.
// The catalog lists one installed version per guardrail, and a gateway serves any version of the major it has.
func sameMajorVersion(a, b string) bool {
	return guardrailMajor(a) == guardrailMajor(b)
}

// guardrailMajor returns the major segment of a version, without any leading "v"/"V".
func guardrailMajor(version string) string {
	version = strings.TrimSpace(version)
	version = strings.TrimPrefix(strings.TrimPrefix(version, "v"), "V")
	major, _, _ := strings.Cut(version, ".")
	return major
}

// credentialParamNames are parameter names, lowercased with separators
// removed, that carry a credential. Policy schemas mark no parameter as
// sensitive, so the name is the signal; vendor keys a gateway holds itself are
// systemParameters and never reach params.
var credentialParamNames = []string{
	"apikey", "secret", "password", "passwd", "passphrase", "credential",
	"accesskey", "privatekey", "subscriptionkey", "accountkey",
	"accesstoken", "authtoken", "bearertoken", "refreshtoken", "idtoken", "sessiontoken",
}

// credentialParam returns the dotted path of the first parameter in params
// whose name holds a credential, at any depth, or "". A name that is exactly
// "key" or "token" counts too, but names such as keywords or maxTokens do not.
func credentialParam(params map[string]any, prefix string) string {
	// params may itself be a header entry, such as a top-level {"name": "Authorization", "value": ...}.
	if isCredentialHeaderEntry(params) {
		if prefix == "" {
			return "value"
		}
		return prefix + ".value"
	}
	for name, value := range params {
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		if isCredentialName(name) {
			return path
		}
		if p := credentialInValue(value, path); p != "" {
			return p
		}
	}
	return ""
}

// credentialInValue scans one parameter value for a credential, descending through maps and through lists at any
// depth, lists of lists included.
func credentialInValue(value any, path string) string {
	switch v := value.(type) {
	case map[string]any:
		return credentialParam(v, path)
	case []any:
		for i, item := range v {
			if p := credentialInValue(item, fmt.Sprintf("%s[%d]", path, i)); p != "" {
				return p
			}
		}
	}
	return ""
}

// redactedValue replaces a credential-named param in tool output.
const redactedValue = "[redacted]"

// redactCredentialParams returns a copy of params with the value of every
// credential-named key, at any depth, replaced by redactedValue, by the test
// credentialParam applies. params itself is left as it is.
func redactCredentialParams(params map[string]any) map[string]any {
	if params == nil {
		return nil
	}
	out := make(map[string]any, len(params))
	header := isCredentialHeaderEntry(params)
	for name, value := range params {
		if isCredentialName(name) || (header && name == "value") {
			out[name] = redactedValue
			continue
		}
		out[name] = redactCredentialValue(value)
	}
	return out
}

func redactCredentialValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return redactCredentialParams(v)
	case []any:
		items := make([]any, len(v))
		for i, item := range v {
			items[i] = redactCredentialValue(item)
		}
		return items
	default:
		return value
	}
}

// credentialHeaderNames are header names, normalized as isCredentialName does, whose value is a credential.
var credentialHeaderNames = []string{"authorization", "proxyauthorization", "cookie", "setcookie"}

// isCredentialHeaderEntry reports whether m is a header entry, such as set-headers takes, {"name": ..., "value": ...},
// that names a credential header: Authorization, Cookie or any credential-named header such as X-API-Key. Its value
// is a credential even though the parameter is named "value".
// isCredentialHeaderName reports whether name is a header whose value is a credential, such as Authorization or Cookie.
func isCredentialHeaderName(name string) bool {
	normalized := normalizeParamName(name)
	for _, h := range credentialHeaderNames {
		if normalized == h {
			return true
		}
	}
	return false
}

func isCredentialHeaderEntry(m map[string]any) bool {
	name, ok := m["name"].(string)
	if !ok {
		return false
	}
	if _, has := m["value"]; !has {
		return false
	}
	return isCredentialName(name) || isCredentialHeaderName(name)
}

// normalizeParamName lowercases name and removes the separators - _ . and space.
func normalizeParamName(name string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || r == '.' || r == ' ' {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
}

func isCredentialName(name string) bool {
	normalized := normalizeParamName(name)
	if normalized == "key" || normalized == "token" {
		return true
	}
	for _, c := range credentialParamNames {
		if strings.Contains(normalized, c) {
			return true
		}
	}
	return false
}

func toModelGuardrails(guardrails []guardrailInput) ([]gwmodels.LLMPolicy, error) {
	if err := validateGuardrails(guardrails); err != nil {
		return nil, err
	}
	out := make([]gwmodels.LLMPolicy, 0, len(guardrails))
	for _, g := range guardrails {
		params := g.Params
		if params == nil {
			params = map[string]any{}
		}
		out = append(out, gwmodels.LLMPolicy{
			Name:    strings.TrimSpace(g.Name),
			Version: strings.TrimSpace(g.Version),
			Paths:   []gwmodels.LLMPolicyPath{{Path: guardrailPathAll, Methods: []string{"*"}, Params: params}},
		})
	}
	return out, nil
}
