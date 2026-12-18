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

package gwsvc

import (
	"context"
	"slices"
	"sort"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// Hub categories that decide which picker a policy belongs to. Matched exactly as the hub sends them.
const (
	hubCategoryMCP        = "MCP"
	hubCategoryAI         = "AI"
	hubCategoryGuardrails = "Guardrails"
	// HubCategoryRouting is the category of the policies that choose a Model's target per request.
	HubCategoryRouting = "Routing"
)

// gatewayMCPPolicy describes a policy the gateways ship for MCP proxies that the policy hub does not list under MCP.
type gatewayMCPPolicy struct {
	// Major is the major version this description is for; a gateway reporting another major is not matched.
	Major       string
	DisplayName string
	Description string
	Categories  []string
}

// gatewayOnlyMCPPolicies are the subscription policies an MCP proxy's plans rely on. The hub does not list them
// under MCP, so without this table the MCP catalog would leave them out while the gateways run them. Each, at its
// major, is listed in the MCP catalog and never the LLM one, whatever the hub's categories say; a hub entry that lists
// it under MCP only supplies its display fields.
var gatewayOnlyMCPPolicies = map[string]gatewayMCPPolicy{
	"subscription-validation": {
		Major:       "v2",
		DisplayName: "Subscription Validation",
		Description: "Checks that the caller holds an active subscription to this MCP server (the Subscription-Key " +
			"header) and records its plan for the rate-limit policies after it.",
		Categories: []string{hubCategoryMCP, "Subscription"},
	},
	"subscription-tool-ratelimit": {
		Major:       "v1",
		DisplayName: "Subscription Tool Rate Limit",
		Description: "Limits tool calls to the tool-call limits of the caller's subscription plan.",
		Categories:  []string{hubCategoryMCP, "Subscription"},
	},
}

// gatewayOnlyMCPPolicyFor returns the gatewayOnlyMCPPolicies entry for a policy at that entry's major version.
func gatewayOnlyMCPPolicyFor(name, version string) (gatewayMCPPolicy, bool) {
	p, ok := gatewayOnlyMCPPolicies[name]
	if !ok || normalizePolicyVersionToMajor(version) != p.Major {
		return gatewayMCPPolicy{}, false
	}
	return p, true
}

// hubPolicyMatchesKind reports whether a hub policy's categories put it in the given catalog kind.
func hubPolicyMatchesKind(kind gwmodels.PolicyCatalogKind, categories []string) bool {
	for _, c := range categories {
		switch kind {
		case gwmodels.PolicyCatalogKindMCP:
			if c == hubCategoryMCP {
				return true
			}
		case gwmodels.PolicyCatalogKindLLM, gwmodels.PolicyCatalogKindModel:
			if c == hubCategoryAI || c == hubCategoryGuardrails {
				return true
			}
		case gwmodels.PolicyCatalogKindRouting:
			if c == HubCategoryRouting {
				return true
			}
		}
	}
	return false
}

// hubPolicyByName keeps one hub entry per name: the one flagged latest, else the highest version.
func hubPolicyByName(hub []HubPolicy) map[string]HubPolicy {
	byName := make(map[string]HubPolicy, len(hub))
	for _, p := range hub {
		cur, ok := byName[p.Name]
		if !ok || hubPolicyPreferred(p, cur) {
			byName[p.Name] = p
		}
	}
	return byName
}

// hubPolicyPreferred reports whether candidate should replace current.
func hubPolicyPreferred(candidate, current HubPolicy) bool {
	if candidate.IsLatest != current.IsLatest {
		return candidate.IsLatest
	}
	return compareVersions(candidate.Version, current.Version) > 0
}

// firstNonEmpty returns the first non-empty value, or "".
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return append([]string{}, s...)
}

// buildPolicyCatalog merges installed gateway policies with the policy hub for one picker kind, one row per name and
// major. Installed policies come first, then the rest; both sorted by name and version.
//
// Which kind a gateway-reported policy belongs to (see gatewayRowHub): a custom policy (managedBy organization) is
// listed in both kinds, whatever the hub says about its name, and the gatewayOnlyMCPPolicies are MCP only. When the
// hub is unavailable (hubOK false) nothing is known about categories, so every other policy is listed in both kinds:
// the built-in MCP policies (mcp-rewrite, mcp-acl-list) must stay selectable and saved ones must not look missing.
// When the hub is available, a policy takes its kind from the hub's categories, and one the hub does not know is
// listed in the LLM kind only, so the MCP catalog never shows more than hub MCP policies the gateways carry.
//
// A major on only some gateways is a disabled row naming the gateways that lack it. A major on none is listed from the
// hub, unless another major of the name is installed.
func buildPolicyCatalog(kind gwmodels.PolicyCatalogKind, installed installedPolicies,
	hub []HubPolicy, hubOK bool,
) []gwmodels.PolicyCatalogItem {
	var hubByName map[string]HubPolicy
	if hubOK {
		hubByName = hubPolicyByName(hub)
	}
	items := []gwmodels.PolicyCatalogItem{}
	source := func(name, version string) gwmodels.PolicyCatalogSource {
		if installed.customAt(name, version) {
			return gwmodels.PolicyCatalogSourceCustom
		}
		return gwmodels.PolicyCatalogSourceHub
	}

	// Majors every reporting gateway has.
	for name, versions := range installed.ByName {
		for _, m := range versions {
			h, ok := gatewayRowHub(kind, installed, hubByName, hubOK, name, m.Version)
			if !ok {
				continue
			}
			items = append(items, gwmodels.PolicyCatalogItem{
				Name:             name,
				Version:          m.Version,
				DisplayName:      firstNonEmpty(m.DisplayName, h.DisplayName, name),
				Description:      firstNonEmpty(m.Description, h.Description),
				Source:           source(name, m.Version),
				Status:           gwmodels.PolicyCatalogStatusInstalled,
				Categories:       nonNilStrings(h.Categories),
				Parameters:       m.Parameters,
				SystemParameters: m.SystemParameters,
			})
		}
	}

	// Majors only some gateways have: a disabled row from the definition those gateways reported, falling back to
	// the hub and then the bare name. It carries no settings form. The hub's own major is left to the hub row below.
	for name, partials := range installed.Partial {
		for _, partial := range partials {
			if hubRowCovers(kind, installed, hubByName, name, partial.Item.Version) {
				continue
			}
			h, ok := gatewayRowHub(kind, installed, hubByName, hubOK, name, partial.Item.Version)
			if !ok {
				continue
			}
			items = append(items, gwmodels.PolicyCatalogItem{
				Name:        name,
				Version:     partial.Item.Version,
				DisplayName: firstNonEmpty(partial.Item.DisplayName, h.DisplayName, name),
				Description: firstNonEmpty(partial.Item.Description, h.Description),
				Source:      source(name, partial.Item.Version),
				Status:      gwmodels.PolicyCatalogStatusNotInstalled,
				MissingOn:   append([]gatewayRef(nil), partial.MissingOn...),
				Categories:  nonNilStrings(h.Categories),
			})
		}
	}

	// Hub policies whose major is not installed: on only some gateways (missingOn names those lacking it), or on none
	// (missingOn empty), when no other major of the name is installed either.
	for name, h := range hubByName {
		if !hubRowListed(kind, installed, name, h) {
			continue
		}
		partial, _ := installed.partialAt(name, normalizePolicyVersionToMajor(h.Version))
		items = append(items, gwmodels.PolicyCatalogItem{
			Name:        name,
			Version:     h.Version,
			DisplayName: firstNonEmpty(h.DisplayName, name),
			Description: h.Description,
			Source:      gwmodels.PolicyCatalogSourceHub,
			Status:      gwmodels.PolicyCatalogStatusNotInstalled,
			MissingOn:   append([]gatewayRef(nil), partial.MissingOn...),
			Categories:  nonNilStrings(h.Categories),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		iInstalled := items[i].Status == gwmodels.PolicyCatalogStatusInstalled
		jInstalled := items[j].Status == gwmodels.PolicyCatalogStatusInstalled
		if iInstalled != jInstalled {
			return iInstalled
		}
		if items[i].Name != items[j].Name {
			return items[i].Name < items[j].Name
		}
		return compareVersions(items[i].Version, items[j].Version) < 0
	})
	return items
}

// gatewayRowHub decides whether a policy the gateways report at version belongs in kind, and returns the hub entry
// whose fields fill in what the gateways' definition leaves out.
func gatewayRowHub(kind gwmodels.PolicyCatalogKind, installed installedPolicies, hubByName map[string]HubPolicy,
	hubOK bool, name, version string,
) (HubPolicy, bool) {
	h, known := hubByName[name]
	gatewayOnly, isGatewayOnly := gatewayOnlyMCPPolicyFor(name, version)
	// MCP only, whether or not the hub is reachable, what it says or who manages it: these are never guardrails.
	if isGatewayOnly && kind != gwmodels.PolicyCatalogKindMCP {
		return HubPolicy{}, false
	}
	if installed.customAt(name, version) {
		return h, true
	}
	if isGatewayOnly {
		described := HubPolicy{
			DisplayName: gatewayOnly.DisplayName, Description: gatewayOnly.Description, Categories: gatewayOnly.Categories,
		}
		if known && hubPolicyMatchesKind(gwmodels.PolicyCatalogKindMCP, h.Categories) {
			described.DisplayName = firstNonEmpty(h.DisplayName, described.DisplayName)
			described.Description = firstNonEmpty(h.Description, described.Description)
			described.Categories = h.Categories
		}
		return described, true
	}
	if known {
		return h, hubListsInKind(kind, name, h.Categories)
	}
	return HubPolicy{}, !hubOK || kind == gwmodels.PolicyCatalogKindLLM || kind == gwmodels.PolicyCatalogKindModel ||
		(kind == gwmodels.PolicyCatalogKindRouting && modelRoutingPolicies[name])
}

// hubListsInKind reports whether a policy the hub knows belongs in kind: by its categories, or, in the Model
// catalog, because it is a Model rate limit, or, in the routing catalog, because it is a known Model router, whatever
// category the hub files it under.
func hubListsInKind(kind gwmodels.PolicyCatalogKind, name string, categories []string) bool {
	return hubPolicyMatchesKind(kind, categories) ||
		(kind == gwmodels.PolicyCatalogKindModel && modelRateLimitPolicies[name]) ||
		(kind == gwmodels.PolicyCatalogKindRouting && modelRoutingPolicies[name])
}

// hubRowCovers reports whether the hub row lists the name at version's major, so the gateway row is not repeated.
func hubRowCovers(kind gwmodels.PolicyCatalogKind, installed installedPolicies, hubByName map[string]HubPolicy,
	name, version string,
) bool {
	h, known := hubByName[name]
	return known && normalizePolicyVersionToMajor(h.Version) == normalizePolicyVersionToMajor(version) &&
		hubRowListed(kind, installed, name, h)
}

// hubRowListed reports whether the hub entry for name is listed as a row of its own in kind.
func hubRowListed(kind gwmodels.PolicyCatalogKind, installed installedPolicies, name string, h HubPolicy) bool {
	if installed.customAt(name, h.Version) || !hubListsInKind(kind, name, h.Categories) {
		return false
	}
	_, gatewayOnly := gatewayOnlyMCPPolicyFor(name, h.Version)
	if gatewayOnly && kind != gwmodels.PolicyCatalogKindMCP {
		return false
	}
	major := normalizePolicyVersionToMajor(h.Version)
	if installed.installedAt(name, major) {
		return false
	}
	_, partial := installed.partialAt(name, major)
	if gatewayOnly {
		// Listed only while gateways report it: a hub entry alone describes it, it does not list it.
		return partial
	}
	return partial || len(installed.ByName[name]) == 0
}

// buildCatalogResponse resolves the gateways for the artifacts, reads what they have installed and merges it with
// the policy hub snapshot. A nil hub counts as unavailable.
func buildCatalogResponse(ctx context.Context, kind gwmodels.PolicyCatalogKind, gatewayRepo gwrepo.GatewayRepository,
	deploymentRepo gwrepo.DeploymentRepository, hub PolicyHubClient, orgUUID string, artifactUUIDs []uuid.UUID,
) (*gwmodels.PolicyCatalogResponse, error) {
	gateways, scope, err := resolveCatalogGateways(ctx, gatewayRepo, deploymentRepo, orgUUID, artifactUUIDs)
	if err != nil {
		return nil, err
	}
	var hubPolicies []HubPolicy
	hubOK := false
	if hub != nil {
		hubPolicies, hubOK = hub.Snapshot(ctx)
	}
	collected := collectInstalledPolicies(ctx, gateways)
	items := buildPolicyCatalog(kind, collected, hubPolicies, hubOK)
	items = keepCatalogKind(kind, items)
	return &gwmodels.PolicyCatalogResponse{
		Count:             int32(len(items)),
		List:              items,
		HubAvailable:      hubOK,
		AvailabilityScope: scope,
		// No reporting gateway means installed/not_installed is unknown, not "everything is missing"; so does a
		// gateway whose manifest could not be read, since the others alone would decide what is installed.
		AvailabilityKnown:  len(collected.Reporting) > 0 && !collected.ReadFailed,
		ManifestReadFailed: collected.ReadFailed,
	}, nil
}

// keepCatalogKind leaves out what the gateways report that the picker does not take. The LLM catalog is the guardrail
// catalog: the gateways also report auth, rate-limit, routing and MCP policies, and those are never guardrails. The
// Model catalog is the guardrails and the Model rate limits. The routing catalog is the policies filed under Routing:
// a custom policy, listed in every kind, stays only when its categories say it routes, and a known Model router the
// hub does not describe (the hub is unreachable, or files it elsewhere) is filed under Routing here, so every row of
// this catalog carries that category. A Model router listed at another major version than v1 is left out, as a Model
// may only name those routers at v1.
func keepCatalogKind(kind gwmodels.PolicyCatalogKind, items []gwmodels.PolicyCatalogItem) []gwmodels.PolicyCatalogItem {
	var keep func(name string) bool
	switch kind {
	case gwmodels.PolicyCatalogKindLLM:
		keep = IsGuardrailPolicy
	case gwmodels.PolicyCatalogKindModel:
		keep = IsModelPolicy
	case gwmodels.PolicyCatalogKindRouting:
		items = slices.DeleteFunc(items, func(item gwmodels.PolicyCatalogItem) bool {
			if modelRoutingPolicies[item.Name] {
				return normalizePolicyVersionToMajor(item.Version) != builtInRouterVersion
			}
			return !slices.Contains(item.Categories, HubCategoryRouting)
		})
		for i := range items {
			if !slices.Contains(items[i].Categories, HubCategoryRouting) {
				items[i].Categories = append(items[i].Categories, HubCategoryRouting)
			}
		}
		return items
	default:
		return items
	}
	return slices.DeleteFunc(items, func(item gwmodels.PolicyCatalogItem) bool { return !keep(item.Name) })
}
