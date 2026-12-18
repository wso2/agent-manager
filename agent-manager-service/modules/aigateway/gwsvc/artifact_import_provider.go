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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

const (
	msgTwinTemplateRefusesProvider = "template %q is a different template in Agent Control Plane"
	// importedProviderCreator is the creator recorded on the gateway config of an imported provider.
	importedProviderCreator = "gateway-import"
)

// providerFromPush maps a pushed LlmProvider to the core's provider and the gateway config the module keeps of it.
// The credential is the pushed text, unchanged: a template reference stays a reference.
func providerFromPush(cfg json.RawMessage) (managedv1.Provider, gwmodels.LLMProviderConfig, error) {
	var doc LLMProviderDeploymentYAML
	if err := json.Unmarshal(cfg, &doc); err != nil {
		return managedv1.Provider{}, gwmodels.LLMProviderConfig{}, newItemError("configuration is not a valid %s", kindLLMProvider)
	}
	spec := doc.Spec
	if spec.DisplayName == "" || spec.Template == "" {
		return managedv1.Provider{}, gwmodels.LLMProviderConfig{}, newItemError("%s needs a displayName and a template", kindLLMProvider)
	}
	provider := managedv1.Provider{Handle: doc.Metadata.Name, DisplayName: spec.DisplayName, Template: spec.Template}
	main, err := importEndpoint(cfg)
	if err != nil {
		return managedv1.Provider{}, gwmodels.LLMProviderConfig{}, err
	}
	if spec.Upstream != nil {
		main.APIVersion = spec.Upstream.APIVersion // Models send it, as for a provider made in Agent Control Plane
	}
	provider.Main = main

	gw := gwmodels.LLMProviderConfig{
		Name: spec.DisplayName, Handle: provider.Handle, Version: spec.Version, Template: spec.Template,
		Resilience: spec.Resilience, AccessControl: spec.AccessControl, RateLimiting: spec.RateLimiting,
		Exposure: spec.Exposure,
	}
	switch gw.Exposure {
	case "", gwmodels.LLMProviderExposureRoute, gwmodels.LLMProviderExposureNone:
	default:
		return managedv1.Provider{}, gwmodels.LLMProviderConfig{}, newItemError("spec.exposure must be route or none")
	}
	gw.Security, gw.Policies = importedLLMSecurity(spec.Security, spec.Policies)
	if spec.Context != "" {
		gw.Context = &spec.Context
	}
	if spec.VHost != "" {
		gw.VHost = &spec.VHost
	}
	return provider, gw, nil
}

// importEndpoint is the core's main endpoint for the flat upstream a gateway pushes: a url or a ref, and its auth.
// A ref's TLS and timeout are kept only in the placement content, as the core endpoint has no field for them.
func importEndpoint(cfg json.RawMessage) (*managedv1.Endpoint, error) {
	resolved, auth, err := importUpstreamAndAuth(cfg)
	if err != nil {
		return nil, err
	}
	ep := &managedv1.Endpoint{URL: resolved.URL}
	if auth != nil {
		if auth.Type != nil {
			ep.AuthType = *auth.Type
		}
		if auth.Header != nil {
			ep.AuthHeader = *auth.Header
		}
		if auth.Value != nil && *auth.Value != "" {
			value := *auth.Value
			ep.Credential = &value
		}
	}
	return ep, nil
}

// importUpstreamAndAuth is the resolved flat upstream at spec.upstream and its auth, which is nil when it has none.
func importUpstreamAndAuth(cfg json.RawMessage) (importUpstream, *gwmodels.UpstreamAuth, error) {
	path := []string{"spec", "upstream"}
	resolved, err := resolveImportUpstream(cfg, path...)
	if err != nil {
		return importUpstream{}, nil, err
	}
	raw, err := descendRaw(cfg, path)
	if err != nil {
		return importUpstream{}, nil, err
	}
	var node struct {
		Auth *gwmodels.UpstreamAuth `json:"auth"`
	}
	if err := json.Unmarshal(raw, &node); err != nil {
		return importUpstream{}, nil, newItemError("upstream is not an object")
	}
	return resolved, node.Auth, nil
}

// dropEmptyAuthValue makes an empty pushed credential no credential, so nothing is sealed for it.
func dropEmptyAuthValue(auth *gwmodels.UpstreamAuth) {
	if auth != nil && auth.Value != nil && *auth.Value == "" {
		auth.Value = nil
	}
}

// descendRaw is the JSON at path in cfg.
func descendRaw(cfg json.RawMessage, path []string) (json.RawMessage, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(cfg, &root); err != nil {
		return nil, newItemError("configuration is not a JSON object")
	}
	return descend(root, path)
}

// withoutUpstreamAuthValues is cfg with the value of every auth under spec.upstream and spec.upstreamDefinitions
// removed, so that what the placement records holds no credential.
func withoutUpstreamAuthValues(cfg json.RawMessage) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(cfg))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	for _, spec := range membersNamed(doc, "spec") {
		if specMap, ok := spec.(map[string]any); ok {
			for _, name := range []string{"upstream", "upstreamDefinitions"} {
				for _, upstream := range membersNamed(specMap, name) {
					dropAuthValues(upstream)
				}
			}
		}
	}
	return json.Marshal(doc)
}

// membersNamed is every member of obj whose key matches name in any case, as encoding/json matches a struct field.
func membersNamed(obj map[string]any, name string) []any {
	var out []any
	for k, v := range obj {
		if strings.EqualFold(k, name) {
			out = append(out, v)
		}
	}
	return out
}

func dropAuthValues(v any) {
	switch x := v.(type) {
	case map[string]any:
		for _, a := range membersNamed(x, "auth") {
			if auth, ok := a.(map[string]any); ok {
				for k := range auth {
					if strings.EqualFold(k, "value") {
						delete(auth, k)
					}
				}
			}
		}
		for _, child := range x {
			dropAuthValues(child)
		}
	case []any:
		for _, child := range x {
			dropAuthValues(child)
		}
	}
}

// providerImporter keeps a gateway's LLM providers as core providers the module manages, with the gateway's own
// copy recorded as a placement. Two gateways may push one handle: the newest revision wins the core row.
type providerImporter struct {
	svc *ArtifactImportService
}

func (i *providerImporter) kind() string { return kindLLMProvider }

// unchanged is true when the module's row and this gateway's placement already hold this revision and status.
func (i *providerImporter) unchanged(_ context.Context, in importInput) (string, bool) {
	row, ok := in.Snapshot.Managed[coreKindName(string(managedv1.LLMProvider))][in.Handle]
	if !ok || row.Revision != in.Revision {
		return "", false
	}
	id, err := uuid.Parse(row.ID)
	if err != nil {
		return "", false
	}
	placed, ok := in.Snapshot.Placed[id]
	if !ok || placed.Revision != in.Revision || placed.Status != in.Status {
		return "", false
	}
	return row.ID, true
}

// apply writes the core provider, the module's rows and this gateway's placement in one managed unit.
func (i *providerImporter) apply(ctx context.Context, in importInput) importOutcome {
	provider, gwConfig, err := providerFromPush(in.Config)
	if err != nil {
		return importOutcome{Err: err}
	}
	s := i.svc
	refused, err := s.imports.TemplateRefused(ctx, nil, in.OUID, in.Gateway.UUID, provider.Template)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to read the refusals of template %q: %w", provider.Template, err)}
	}
	if refused {
		return importOutcome{Err: newItemError(msgTwinTemplateRefusesProvider, provider.Template)}
	}
	content, err := withoutUpstreamAuthValues(in.Config)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to encode the content of provider %q: %w", in.Handle, err)}
	}

	item := managedv1.Item[managedv1.Provider]{Spec: provider, Revision: in.Revision, SourceLabel: in.SourceLabel}
	var id string
	var itemErr error
	var resync bool
	err = s.managed.Do(ctx, func(ctx context.Context, u modkit.ManagedTx) error {
		// The core reruns the function on a retry, so nothing carries over from an earlier run.
		id, itemErr, resync = "", nil, false
		// A push made before this gateway removed the provider is stale: it changes nothing, the core row included.
		removedID, err := i.removedSince(ctx, u.Tx(), in)
		if err != nil || removedID != "" {
			id = removedID
			return err
		}
		res, err := managedv1.Apply(u, managedv1.LLMProvider, item)
		var clash *modkit.ClashError
		if errors.As(err, &clash) {
			return i.svc.refusedClash(ctx, u, in, gwmodels.CoreKindProvider, clash, &itemErr)
		}
		if err != nil {
			return applyError("provider", in.Handle, err)
		}
		id = res.ID
		if err := i.record(ctx, u.Tx(), in, res, gwConfig, content); err != nil {
			return err
		}
		// No proxy can be provisioned over a provider created just now.
		resync = res.Outcome == modkit.OutcomeUpdated
		return nil
	})
	if errors.Is(err, gwrepo.ErrImportRemoved) {
		// The gateway removed the provider while this older push ran, so the unit rolled back: it changed nothing.
		return importOutcome{ID: id}
	}
	if err != nil {
		return importOutcome{Err: err}
	}
	return importOutcome{ID: id, Err: itemErr, SyncProxies: resync}
}

// removedSince is the provider's id when this gateway removed its import after the pushed revision, and "" otherwise.
func (i *providerImporter) removedSince(ctx context.Context, tx *gorm.DB, in importInput) (string, error) {
	claim, err := i.svc.imports.Claim(ctx, tx, in.OUID, gwmodels.CoreKindProvider, in.Handle)
	if err != nil {
		return "", fmt.Errorf("failed to read the claim on provider %q: %w", in.Handle, err)
	}
	if claim == nil || claim.Detached {
		return "", nil
	}
	artifactID, err := uuid.Parse(claim.CoreID)
	if err != nil {
		return "", fmt.Errorf("the claim on provider %q names an id that is not a UUID: %w", in.Handle, err)
	}
	removed, err := i.svc.deployments.ImportRemovedAfter(ctx, tx, i.placement(in, artifactID), in.Revision)
	if err != nil {
		return "", fmt.Errorf("failed to read the placement of provider %q: %w", in.Handle, err)
	}
	if !removed {
		return "", nil
	}
	return claim.CoreID, nil
}

// record writes what the module keeps of an applied provider. The gateway config follows the winning revision, so
// a stale push from a second gateway leaves it alone.
func (i *providerImporter) record(
	ctx context.Context, tx *gorm.DB, in importInput, res modkit.ApplyResult, gwConfig gwmodels.LLMProviderConfig,
	content []byte,
) error {
	s := i.svc
	artifactID, err := uuid.Parse(res.ID)
	if err != nil {
		return fmt.Errorf("the core gave provider %q an id that is not a UUID: %w", in.Handle, err)
	}
	mark, err := s.imports.Mark(ctx, tx, in.OUID, artifactID)
	if err != nil {
		return fmt.Errorf("failed to read the mark of provider %q: %w", in.Handle, err)
	}
	// A mark means the artifact and gateway config rows exist, so a stale push leaves them alone.
	if res.Outcome != modkit.OutcomeStale || mark == nil {
		stored := &gwmodels.LLMProvider{
			UUID: artifactID, OrgID: in.OUID, CreatedBy: importedProviderCreator, TemplateHandle: gwConfig.Template,
			Configuration: gwConfig,
		}
		if err := s.providers.SaveGatewayConfigTx(ctx, tx, stored); err != nil {
			return fmt.Errorf("failed to store the gateway config of provider %q: %w", in.Handle, err)
		}
		kind := gwmodels.CoreKindProvider
		if err := s.imports.MarkImported(ctx, tx, gwmodels.ImportedArtifact{
			ArtifactUUID: artifactID, OUID: in.OUID, CoreKind: &kind, CoreID: &res.ID, SourceLabel: in.SourceLabel,
		}); err != nil {
			return fmt.Errorf("failed to mark provider %q imported: %w", in.Handle, err)
		}
	}
	if err := s.imports.PutClaim(ctx, tx, gwmodels.ImportClaim{
		OUID: in.OUID, Kind: gwmodels.CoreKindProvider, Handle: in.Handle, CoreID: res.ID,
	}); err != nil {
		return fmt.Errorf("failed to claim provider %q: %w", in.Handle, err)
	}
	_, err = s.deployments.RecordImported(ctx, tx, i.placement(in, artifactID), &gwmodels.Deployment{Content: content},
		in.Status, in.Revision)
	if err != nil {
		return fmt.Errorf("failed to record the placement of provider %q: %w", in.Handle, err)
	}
	return nil
}

func (i *providerImporter) placement(in importInput, artifactID uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{
			OUID: in.OUID, ArtifactUUID: artifactID, Kind: gwmodels.KindLLMProvider, Handle: in.Handle,
		},
		GatewayUUID: in.Gateway.UUID,
	}
}

// remove records that this gateway no longer runs the provider. The core row and the module's rows stay.
func (i *providerImporter) remove(ctx context.Context, in importInput) importOutcome {
	s := i.svc
	claim, err := s.imports.Claim(ctx, nil, in.OUID, gwmodels.CoreKindProvider, in.Handle)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to read the claim on provider %q: %w", in.Handle, err)}
	}
	if claim == nil || claim.Detached {
		return importOutcome{}
	}
	artifactID, err := uuid.Parse(claim.CoreID)
	if err != nil {
		return importOutcome{Err: fmt.Errorf("the claim on provider %q names an id that is not a UUID: %w", in.Handle, err)}
	}
	now := time.Now()
	at := in.UpdatedAt
	if at.IsZero() {
		at = now
	}
	at = clampImportTime(at, now)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, err := s.deployments.RecordImportRemoved(ctx, tx, i.placement(in, artifactID), at)
		return err
	})
	if err != nil {
		return importOutcome{Err: fmt.Errorf("failed to record the removal of provider %q: %w", in.Handle, err)}
	}
	return importOutcome{ID: claim.CoreID}
}
