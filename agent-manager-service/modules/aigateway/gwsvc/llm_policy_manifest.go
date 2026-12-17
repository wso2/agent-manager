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
	"fmt"
	"log/slog"
	"maps"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// llmPolicyManifestItem is one policy definition reported by a gateway's pushed
// manifest. LLM guardrail and MCP policy listings both read manifests through this
// path, merged with the policy hub by buildCatalogResponse.
type llmPolicyManifestItem struct {
	Name             string
	Version          string
	DisplayName      string
	Description      string
	ManagedBy        string
	Parameters       map[string]interface{}
	SystemParameters map[string]interface{}
}

// listCatalogGateways is the gateways whose reported policies make up an org-wide policy catalog: the active managed
// ones. A self-hosted gateway runs whatever bundle its operator installed; one older bundle would narrow the catalog
// for the whole org.
func listCatalogGateways(ctx context.Context, gatewayRepo gwrepo.GatewayRepository, orgUUID string) ([]*gwmodels.Gateway, error) {
	active := true
	gateways, err := gatewayRepo.ListWithFiltersCtx(ctx, gwrepo.GatewayFilterOptions{
		OrganizationID: orgUUID,
		Status:         &active,
		Hosting:        gwmodels.GatewayHostingManaged,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list active gateways: %w", err)
	}
	return gateways, nil
}

// resolveCatalogGateways returns the gateways a policy catalog is checked against. When the artifacts are placed on at
// least one gateway of the org, those gateways (of any hosting) are returned with the deployed scope. Otherwise (no
// artifacts, no deployment repository, or none placed) the org's active managed gateways are returned with the
// org_managed scope. A resource deployed through several artifacts, as an MCP proxy is, passes all of them.
func resolveCatalogGateways(ctx context.Context, gatewayRepo gwrepo.GatewayRepository, deploymentRepo gwrepo.DeploymentRepository, orgUUID string, artifactUUIDs []uuid.UUID) ([]*gwmodels.Gateway, gwmodels.PolicyAvailabilityScope, error) {
	if gatewayRepo == nil {
		return []*gwmodels.Gateway{}, gwmodels.PolicyAvailabilityScopeOrgManaged, nil
	}
	if deploymentRepo != nil && len(artifactUUIDs) > 0 {
		var gatewayUUIDs []string
		seen := map[string]struct{}{}
		for _, artifactUUID := range artifactUUIDs {
			placed, err := deploymentRepo.PlacedGateways(ctx, orgUUID, artifactUUID)
			if err != nil {
				return nil, "", fmt.Errorf("failed to list deployed gateways: %w", err)
			}
			for _, id := range placed {
				if _, dup := seen[id]; !dup {
					seen[id] = struct{}{}
					gatewayUUIDs = append(gatewayUUIDs, id)
				}
			}
		}

		gateways := make([]*gwmodels.Gateway, 0, len(gatewayUUIDs))
		if len(gatewayUUIDs) > 0 {
			// One org-scoped read: a deployment row can outlive the gateway it points to (e.g. the gateway was since
			// deleted), and such a stale reference is skipped rather than failing the whole listing.
			orgGateways, err := gatewayRepo.GetByOrganizationID(ctx, orgUUID)
			if err != nil {
				return nil, "", fmt.Errorf("failed to get deployed gateways: %w", err)
			}
			byUUID := make(map[string]*gwmodels.Gateway, len(orgGateways))
			for _, gateway := range orgGateways {
				if gateway != nil && gateway.OUID == orgUUID {
					byUUID[gateway.UUID.String()] = gateway
				}
			}
			for _, gatewayUUID := range gatewayUUIDs {
				if gateway, ok := byUUID[gatewayUUID]; ok {
					gateways = append(gateways, gateway)
				}
			}
		}
		if len(gateways) > 0 {
			return gateways, gwmodels.PolicyAvailabilityScopeDeployed, nil
		}
	}

	gateways, err := listCatalogGateways(ctx, gatewayRepo, orgUUID)
	if err != nil {
		return nil, "", err
	}
	return gateways, gwmodels.PolicyAvailabilityScopeOrgManaged, nil
}

// gatewayRef identifies a gateway in catalog results.
type gatewayRef = gwmodels.PolicyCatalogGatewayRef

// installedPolicies is the per-gateway presence of policies across a set of gateways.
type installedPolicies struct {
	// ByName lists, per name, one policy for each major version that every reporting gateway reports, lowest major
	// first. A gateway serves a policy at its major (deployments normalize the version to it), so a major missing on
	// one gateway is not installed, even when that gateway reports another major of the same name.
	ByName map[string][]llmPolicyManifestItem
	// Custom holds, per name, the majors that any reporting gateway marks managedBy "organization". Ownership is
	// per major, like availability: an organization's v2 of a name does not make the hub's v1 of it custom.
	Custom map[string]map[string]bool
	// Partial lists, per name, each major that some but not all reporting gateways report, lowest major first. A name
	// can have both: v1 installed everywhere and v2 on only some gateways.
	Partial map[string][]partialPolicy
	// Reporting lists the gateways that have reported a manifest.
	Reporting []gatewayRef
	// ReadFailed is true when a gateway's manifest could not be read. That gateway is left out of every result, so
	// the others alone would decide what is installed: availability is then not known.
	ReadFailed bool
}

// partialPolicy is one major of a policy that only some reporting gateways report.
type partialPolicy struct {
	// Item is the highest-version definition reported at this major, so the row shows a real name, version and
	// description.
	Item llmPolicyManifestItem
	// MissingOn lists the reporting gateways that do not report this major.
	MissingOn []gatewayRef
}

// customAt reports whether the name at version's major is an organization's own policy.
func (p installedPolicies) customAt(name, version string) bool {
	return p.Custom[name][normalizePolicyVersionToMajor(version)]
}

// installedAt reports whether every reporting gateway has the name at the major.
func (p installedPolicies) installedAt(name, major string) bool {
	for _, item := range p.ByName[name] {
		if normalizePolicyVersionToMajor(item.Version) == major {
			return true
		}
	}
	return false
}

// partialAt returns the major of the name that only some reporting gateways report, if it is one.
func (p installedPolicies) partialAt(name, major string) (partialPolicy, bool) {
	for _, partial := range p.Partial[name] {
		if normalizePolicyVersionToMajor(partial.Item.Version) == major {
			return partial, true
		}
	}
	return partialPolicy{}, false
}

// collectInstalledPolicies computes which policies are installed, custom or missing on which of the given gateways,
// per name and major. A gateway that has not reported a manifest is left out of every result, as in
// intersectLLMPolicies.
func collectInstalledPolicies(ctx context.Context, gateways []*gwmodels.Gateway) installedPolicies {
	result := installedPolicies{
		ByName:    map[string][]llmPolicyManifestItem{},
		Custom:    map[string]map[string]bool{},
		Partial:   map[string][]partialPolicy{},
		Reporting: []gatewayRef{},
	}
	// Read every manifest exactly once: a gateway can push a new manifest at any moment, and every view below must
	// be computed from the same snapshot.
	snapshots, readFailed := snapshotGatewayManifests(ctx, gateways)
	result.ReadFailed = readFailed

	// majorsByGateway holds, per reporting gateway, the major versions it reports for each name.
	majorsByGateway := make([]map[string]map[string]struct{}, 0, len(snapshots))
	// sightings holds every reported definition per name and major, across gateways.
	type nameMajor struct{ name, major string }
	sightings := map[nameMajor][]llmPolicyManifestItem{}
	for _, snapshot := range snapshots {
		gateway := snapshot.gateway
		label := gateway.DisplayName
		if label == "" {
			label = gateway.Name
		}
		result.Reporting = append(result.Reporting, gatewayRef{ID: gateway.UUID.String(), Name: label})
		majors := map[string]map[string]struct{}{}
		// A gateway that lists one name and version twice still counts once in installedDefinition.
		seenVersions := map[string]struct{}{}
		for _, policy := range snapshot.items {
			if policy.Name == "" || policy.Version == "" {
				continue
			}
			major := normalizePolicyVersionToMajor(policy.Version)
			if policy.ManagedBy == "organization" {
				if result.Custom[policy.Name] == nil {
					result.Custom[policy.Name] = map[string]bool{}
				}
				result.Custom[policy.Name][major] = true
			}
			if majors[policy.Name] == nil {
				majors[policy.Name] = map[string]struct{}{}
			}
			majors[policy.Name][major] = struct{}{}
			if _, dup := seenVersions[policy.Name+"\x00"+policy.Version]; dup {
				continue
			}
			seenVersions[policy.Name+"\x00"+policy.Version] = struct{}{}
			key := nameMajor{policy.Name, major}
			sightings[key] = append(sightings[key], policy)
		}
		majorsByGateway = append(majorsByGateway, majors)
	}

	for key, items := range sightings {
		var missing []gatewayRef
		for i, majors := range majorsByGateway {
			if _, ok := majors[key.name][key.major]; !ok {
				missing = append(missing, result.Reporting[i])
			}
		}
		if len(missing) == 0 {
			result.ByName[key.name] = append(result.ByName[key.name], installedDefinition(items, len(majorsByGateway)))
			continue
		}
		result.Partial[key.name] = append(result.Partial[key.name], partialPolicy{Item: highestVersionLLMPolicy(items), MissingOn: missing})
	}
	for name, items := range result.ByName {
		sort.Slice(items, func(i, j int) bool { return compareVersions(items[i].Version, items[j].Version) < 0 })
		result.ByName[name] = items
	}
	for name, partials := range result.Partial {
		sort.Slice(partials, func(i, j int) bool {
			return compareVersions(partials[i].Item.Version, partials[j].Item.Version) < 0
		})
		result.Partial[name] = partials
	}
	return result
}

// installedDefinition picks the definition to list for one name and major that every one of gatewayCount gateways
// reports. That is the highest version every gateway reports exactly; when the gateways disagree within the major (a
// rolling upgrade), it is the lowest version any of them reports, which they all still serve.
func installedDefinition(sightings []llmPolicyManifestItem, gatewayCount int) llmPolicyManifestItem {
	versionCount := map[string]int{}
	byVersion := map[string]llmPolicyManifestItem{}
	for _, item := range sightings {
		if _, seen := byVersion[item.Version]; !seen {
			byVersion[item.Version] = item
		}
		versionCount[item.Version]++
	}
	var best *llmPolicyManifestItem
	for version, count := range versionCount {
		if count < gatewayCount {
			continue
		}
		item := byVersion[version]
		if best == nil || compareVersions(item.Version, best.Version) > 0 {
			best = &item
		}
	}
	if best != nil {
		return *best
	}
	return lowestVersionLLMPolicy(sightings)
}

// intersectLLMPolicies returns, keyed by "name\x00version", the full policy definitions
// available across the given gateways. A policy name+version is "available" if every given
// gateway advertises that exact version (strict intersection). For a policy name where the
// given gateways disagree on version — e.g. a rolling gateway upgrade where some gateways
// still report the old version — policies are assumed backward-compatible: the name falls
// back to the LOWEST version reported by any of the given gateways, using that gateway's
// own metadata, so a previously-applied policy doesn't disappear from the catalog mid-rollout.
// A gateway that has not reported a manifest yet (see gatewayManifest) is left out of the
// intersection rather than emptying it; if none has reported, nothing is available.
func intersectLLMPolicies(gateways []*gwmodels.Gateway) map[string]llmPolicyManifestItem {
	snapshots, _ := snapshotGatewayManifests(context.Background(), gateways)
	return intersectGatewaySnapshots(snapshots)
}

// gatewayManifestSnapshot is one gateway's policy items as read from its manifest at a single point in time.
type gatewayManifestSnapshot struct {
	gateway *gwmodels.Gateway
	items   []llmPolicyManifestItem
}

// snapshotGatewayManifests reads each gateway's manifest exactly once and extracts its policy items. Gateways that
// have not reported a manifest (see gatewayManifestCtx) are left out, and so are gateways whose manifest could not be
// read; readFailed reports the latter, so the caller does not mistake the rest for the whole set.
func snapshotGatewayManifests(ctx context.Context, gateways []*gwmodels.Gateway) (snapshots []gatewayManifestSnapshot, readFailed bool) {
	snapshots = make([]gatewayManifestSnapshot, 0, len(gateways))
	for _, gateway := range gateways {
		manifest, known, err := gatewayManifestCtx(ctx, gateway)
		if err != nil {
			slog.WarnContext(ctx, "failed to read a gateway's policy manifest; policy availability is not known",
				"gatewayID", gateway.UUID.String(), "error", err)
			readFailed = true
			continue
		}
		if !known {
			continue
		}
		snapshots = append(snapshots, gatewayManifestSnapshot{gateway: gateway, items: extractLLMPolicyManifestItems(manifest)})
	}
	return snapshots, readFailed
}

// intersectGatewaySnapshots is the intersection logic of intersectLLMPolicies over already-read manifests.
func intersectGatewaySnapshots(snapshots []gatewayManifestSnapshot) map[string]llmPolicyManifestItem {
	var perGatewayPolicies []map[string]llmPolicyManifestItem
	// byName collects every (gateway, version) sighting per policy name, used for the
	// backward-compatible fallback when strict intersection yields nothing for that name.
	byName := map[string][]llmPolicyManifestItem{}
	// gatewayCountByName counts, per policy name, how many distinct gateways reported it
	// (at any version) — the fallback only applies when EVERY gateway has the name, just
	// disagreeing on version. A name genuinely missing from some gateway stays excluded.
	gatewayCountByName := map[string]int{}
	gatewayCount := 0

	for _, snapshot := range snapshots {
		gatewayCount++
		gatewayPolicies := map[string]llmPolicyManifestItem{}
		namesOnThisGateway := map[string]struct{}{}
		for _, policy := range snapshot.items {
			if policy.Name == "" || policy.Version == "" {
				continue
			}
			key := policy.Name + "\x00" + policy.Version
			gatewayPolicies[key] = policy
			byName[policy.Name] = append(byName[policy.Name], policy)
			namesOnThisGateway[policy.Name] = struct{}{}
		}
		for name := range namesOnThisGateway {
			gatewayCountByName[name]++
		}
		perGatewayPolicies = append(perGatewayPolicies, gatewayPolicies)
	}

	available := map[string]llmPolicyManifestItem{}
	for i, gatewayPolicies := range perGatewayPolicies {
		if i == 0 {
			maps.Copy(available, gatewayPolicies)
			continue
		}
		for key := range available {
			if _, ok := gatewayPolicies[key]; !ok {
				delete(available, key)
			}
		}
	}

	namesInIntersection := map[string]struct{}{}
	for _, policy := range available {
		namesInIntersection[policy.Name] = struct{}{}
	}

	for name, sightings := range byName {
		if _, ok := namesInIntersection[name]; ok {
			continue
		}
		if gatewayCountByName[name] != gatewayCount {
			// Not on every gateway — genuinely unavailable, not a version mismatch.
			continue
		}
		lowest := lowestVersionLLMPolicy(sightings)
		key := lowest.Name + "\x00" + lowest.Version
		available[key] = lowest
	}

	return available
}

// lowestVersionLLMPolicy returns the sighting with the lowest Version among policies that
// share the same Name, using semver-aware numeric comparison per dot-separated segment and
// falling back to a plain string comparison for any version that doesn't parse as numeric
// segments. sightings must be non-empty.
func lowestVersionLLMPolicy(sightings []llmPolicyManifestItem) llmPolicyManifestItem {
	lowest := sightings[0]
	for _, candidate := range sightings[1:] {
		if compareVersions(candidate.Version, lowest.Version) < 0 {
			lowest = candidate
		}
	}
	return lowest
}

// highestVersionLLMPolicy returns the sighting with the highest Version. sightings must be non-empty.
func highestVersionLLMPolicy(sightings []llmPolicyManifestItem) llmPolicyManifestItem {
	highest := sightings[0]
	for _, candidate := range sightings[1:] {
		if compareVersions(candidate.Version, highest.Version) > 0 {
			highest = candidate
		}
	}
	return highest
}

// compareVersions compares two dot-separated version strings segment by segment,
// numerically where possible (so "1.10.0" > "1.9.0", unlike a plain string compare).
// A single optional leading "v"/"V" is stripped from each side first, so "v10" and
// "v2" also compare numerically. If either version has a non-numeric segment, it
// falls back to a plain string compare of the full (original, unstripped) version.
func compareVersions(a, b string) int {
	segmentsA := strings.Split(strings.TrimPrefix(strings.TrimPrefix(a, "v"), "V"), ".")
	segmentsB := strings.Split(strings.TrimPrefix(strings.TrimPrefix(b, "v"), "V"), ".")

	for i := 0; i < len(segmentsA) && i < len(segmentsB); i++ {
		numA, errA := strconv.Atoi(segmentsA[i])
		numB, errB := strconv.Atoi(segmentsB[i])
		if errA != nil || errB != nil {
			return strings.Compare(a, b)
		}
		if numA != numB {
			return numA - numB
		}
	}
	return len(segmentsA) - len(segmentsB)
}

// extractLLMPolicyManifestItems recursively walks a gateway's arbitrarily-shaped,
// self-reported manifest JSON and pulls out every policy definition it can find,
// including the metadata (displayName/description/parameters/systemParameters) the
// LLM guardrail picker needs to render without a policy-hub round-trip. It tolerates
// a few different key names ("name"/"policyName"/"id", "version"/"policyVersion")
// since the manifest shape is not schema-enforced across gateway versions.
func extractLLMPolicyManifestItems(value interface{}) []llmPolicyManifestItem {
	seen := map[string]struct{}{}
	items := make([]llmPolicyManifestItem, 0)
	var walk func(interface{})

	stringValue := func(v interface{}) string {
		if s, ok := v.(string); ok {
			return s
		}
		return ""
	}

	mapValue := func(v interface{}) map[string]interface{} {
		if m, ok := v.(map[string]interface{}); ok {
			return m
		}
		return nil
	}

	lookup := func(values map[string]interface{}, keys ...string) interface{} {
		for _, key := range keys {
			if value, ok := values[key]; ok {
				return value
			}
		}
		return nil
	}

	add := func(entry map[string]interface{}, name, version string) {
		name = strings.TrimSpace(name)
		version = strings.TrimSpace(version)
		if name == "" || version == "" {
			return
		}
		key := name + "\x00" + version
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		items = append(items, llmPolicyManifestItem{
			Name:             name,
			Version:          version,
			DisplayName:      stringValue(lookup(entry, "displayName")),
			Description:      stringValue(lookup(entry, "description")),
			ManagedBy:        stringValue(lookup(entry, "managedBy")),
			Parameters:       mapValue(lookup(entry, "parameters")),
			SystemParameters: mapValue(lookup(entry, "systemParameters")),
		})
	}

	// consumedKeys are a policy's own metadata / JSON-Schema leaves — never
	// containers of OTHER policies. They're skipped during the generic recursive
	// descent so a nested schema object carrying coincidental name+version keys
	// (e.g. a default example {"name":"gpt-4","version":"1.0"} inside a parameter
	// schema) isn't surfaced as a bogus, unrelated policy.
	consumedKeys := map[string]struct{}{
		"parameters":       {},
		"systemParameters": {},
		"displayName":      {},
		"description":      {},
	}

	walk = func(current interface{}) {
		switch typed := current.(type) {
		case []interface{}:
			for _, item := range typed {
				walk(item)
			}
		case []map[string]interface{}:
			for _, item := range typed {
				walk(item)
			}
		case map[string]interface{}:
			name := stringValue(lookup(typed, "name", "policyName", "id"))
			version := stringValue(lookup(typed, "version", "policyVersion"))
			if name != "" && version != "" {
				add(typed, name, version)
			}
			if name != "" {
				if versions, ok := lookup(typed, "versions", "policyVersions").([]interface{}); ok {
					for _, rawVersion := range versions {
						add(typed, name, stringValue(rawVersion))
					}
				}
				if versions, ok := lookup(typed, "versions", "policyVersions").([]string); ok {
					for _, rawVersion := range versions {
						add(typed, name, rawVersion)
					}
				}
			}
			for key, nested := range typed {
				if _, skip := consumedKeys[key]; skip {
					continue
				}
				walk(nested)
			}
		}
	}

	walk(value)
	return items
}
