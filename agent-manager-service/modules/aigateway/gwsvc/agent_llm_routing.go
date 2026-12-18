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
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// maxRoutingTargets bounds an agent's routing targets, as the API spec does.
const maxRoutingTargets = 20

// maxSuspendDuration bounds how long, in seconds, a failed routing target is skipped: a day.
const maxSuspendDuration = 86400

// maxRoutingWeight bounds a routing target's weight.
const maxRoutingWeight = 1000

// routingTransformerVersion is the major version of the gateway's openai-to-* transformers.
const routingTransformerVersion = "v0"

// routingTransformers names, by the built-in template a provider is made from, the transformer that turns the
// OpenAI chat completion an agent sends into the provider's own API. A template not listed is taken to be
// OpenAI-compatible and is called as it is.
var routingTransformers = map[string]string{
	"anthropic":  "openai-to-anthropic-transformer",
	"awsbedrock": "openai-to-bedrock-transformer",
	"gemini":     "openai-to-gemini-transformer",
	"mistralai":  "openai-to-mistral-transformer",
}

// routingUnsupportedTemplates are templates a routed provider cannot have: Azure OpenAI's transformer needs an API
// version that a provider does not record.
var routingUnsupportedTemplates = map[string]bool{
	"azure-openai": true,
}

// providerKeyRef is a provider API key minted for a proxy, to revoke if the operation fails.
type providerKeyRef struct {
	providerUUID string
	keyID        string
}

// validateRoutingRequest checks what a routing request can be checked for without reading anything.
func validateRoutingRequest(r *gwmodels.LLMRoutingConfig) error {
	switch r.Strategy {
	case gwmodels.LLMRoutingStrategyRoundRobin, gwmodels.LLMRoutingStrategyWeighted:
	default:
		return fmt.Errorf("%w: routing strategy must be %q or %q", httpx.ErrInvalidInput,
			gwmodels.LLMRoutingStrategyRoundRobin, gwmodels.LLMRoutingStrategyWeighted)
	}
	if r.SuspendDuration != nil && (*r.SuspendDuration < 0 || *r.SuspendDuration > maxSuspendDuration) {
		return fmt.Errorf("%w: routing suspendDuration must be between 0 and %d seconds", httpx.ErrInvalidInput, maxSuspendDuration)
	}
	if len(r.Targets) == 0 {
		return fmt.Errorf("%w: routing needs at least one target", httpx.ErrInvalidInput)
	}
	if len(r.Targets) > maxRoutingTargets {
		return fmt.Errorf("%w: routing takes at most %d targets", httpx.ErrInvalidInput, maxRoutingTargets)
	}
	seen := make(map[[2]string]bool, len(r.Targets))
	for i, t := range r.Targets {
		if t.ProviderName == "" {
			return fmt.Errorf("%w: routing target %d needs a providerName", httpx.ErrInvalidInput, i)
		}
		if t.Model == "" {
			return fmt.Errorf("%w: routing target %d needs a model", httpx.ErrInvalidInput, i)
		}
		if t.Weight != nil && (*t.Weight < 1 || *t.Weight > maxRoutingWeight) {
			return fmt.Errorf("%w: routing target %d: weight must be between 1 and %d", httpx.ErrInvalidInput, i, maxRoutingWeight)
		}
		key := [2]string{t.ProviderName, t.Model}
		if seen[key] {
			return fmt.Errorf("%w: routing lists model %q of provider %q twice", httpx.ErrInvalidInput, t.Model, t.ProviderName)
		}
		seen[key] = true
	}
	return nil
}

// routingProviderHandles is every provider a routing request names, besides the primary, in first-use order.
func routingProviderHandles(primary string, r *gwmodels.LLMRoutingConfig) []string {
	if r == nil {
		return nil
	}
	var out []string
	for _, t := range r.Targets {
		if t.ProviderName != primary && !slices.Contains(out, t.ProviderName) {
			out = append(out, t.ProviderName)
		}
	}
	return out
}

// resolveRouting checks a routing request against the providers it names and returns the additional providers it
// routes to and the routing to store. It creates nothing.
func (s *agentConfigurationService) resolveRouting(
	ctx context.Context, ouID string, primary *gwmodels.LLMProvider, r *gwmodels.LLMRoutingConfig,
) ([]*gwmodels.LLMProvider, *gwmodels.LLMProxyRouting, error) {
	if r == nil {
		return nil, nil, nil
	}
	if err := validateRoutingRequest(r); err != nil {
		return nil, nil, err
	}
	if _, translated := routingTransformers[primary.TemplateHandle]; translated || routingUnsupportedTemplates[primary.TemplateHandle] {
		return nil, nil, fmt.Errorf("%w: provider %q cannot be the primary provider of routing: the agent calls it "+
			"through the OpenAI API, which its template %q does not serve", httpx.ErrInvalidInput,
			primary.Configuration.Handle, primary.TemplateHandle)
	}
	byHandle := map[string]*gwmodels.LLMProvider{primary.Configuration.Handle: primary}
	var additional []*gwmodels.LLMProvider
	for _, handle := range routingProviderHandles(primary.Configuration.Handle, r) {
		p, err := s.llmProviderRepo.GetByHandle(ctx, handle, ouID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil, fmt.Errorf("provider %s not found: %w", handle, gwerr.ErrLLMProviderNotFound)
			}
			return nil, nil, fmt.Errorf("failed to get provider %s: %w", handle, err)
		}
		if !p.InCatalog {
			return nil, nil, fmt.Errorf("%w: provider %s must be in catalog", httpx.ErrInvalidInput, handle)
		}
		if routingUnsupportedTemplates[p.TemplateHandle] {
			return nil, nil, fmt.Errorf("%w: provider %q of template %q cannot be a routing target", httpx.ErrInvalidInput,
				handle, p.TemplateHandle)
		}
		// A Models-only provider has no route of its own for the agent's proxy to call, as for the primary.
		if err := refuseModelsOnly(p); err != nil {
			return nil, nil, fmt.Errorf("%w: provider %s: %w", httpx.ErrConflict, handle, err)
		}
		byHandle[handle] = p
		additional = append(additional, p)
	}
	routing := &gwmodels.LLMProxyRouting{Strategy: r.Strategy, SuspendDuration: r.SuspendDuration}
	for _, t := range r.Targets {
		target := gwmodels.LLMProxyRoutingTarget{ProviderUUID: byHandle[t.ProviderName].UUID.String(), Model: t.Model}
		if t.Weight != nil {
			target.Weight = *t.Weight
		}
		routing.Targets = append(routing.Targets, target)
	}
	return additional, routing, nil
}

// buildAdditionalProviders returns the proxy's additional providers, each with the proxy's key for the provider's
// route when the provider is secured. A provider existing already holds a key for keeps it; any other secured one
// gets a new key, named keyName and a suffix of its own, which minted lists so a failure can revoke it.
func (s *agentConfigurationService) buildAdditionalProviders(
	ctx context.Context, ouID, keyName string, providers []*gwmodels.LLMProvider,
	existing []gwmodels.LLMProxyAdditionalProvider,
) (out []gwmodels.LLMProxyAdditionalProvider, minted []providerKeyRef, err error) {
	for _, p := range providers {
		ap := gwmodels.LLMProxyAdditionalProvider{ProviderUUID: p.UUID.String(), Handle: p.Configuration.Handle}
		if t, ok := routingTransformers[p.TemplateHandle]; ok {
			ap.Transformer = &gwmodels.LLMProxyTransformer{Type: t, Version: routingTransformerVersion}
		}
		if prior := additionalProvider(existing, ap.ProviderUUID); prior != nil && prior.Auth != nil {
			ap.Auth, ap.KeyName = prior.Auth, prior.KeyName
		} else if p.Configuration.Security.RequiresAPIKey() {
			header, err := providerUpstreamAPIKeyAuth(p)
			if err != nil {
				return nil, minted, err
			}
			ap.KeyName = mintedKeyName(keyName)
			key, err := s.llmProviderAPIKeyService.CreateAPIKey(ctx, ouID, ap.ProviderUUID, &gwmodels.CreateAPIKeyRequest{
				Name:        ap.KeyName,
				DisplayName: ap.KeyName,
				Purpose:     gwmodels.APIKeyPurposeConsoleManaged,
			})
			if err != nil {
				// The key may be stored although its delivery failed; the name is this mint's own, so revoke it.
				if rerr := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, ap.ProviderUUID, ap.KeyName); rerr != nil &&
					!errors.Is(rerr, gwerr.ErrLLMProviderNotFound) {
					s.logger.Warn("Failed to revoke a provider key whose creation failed (best-effort)",
						"providerUUID", ap.ProviderUUID, "keyName", ap.KeyName, "error", rerr)
				}
				return nil, minted, fmt.Errorf("failed to create api key for provider %s: %w", ap.Handle, err)
			}
			minted = append(minted, providerKeyRef{providerUUID: ap.ProviderUUID, keyID: key.KeyID})
			ap.Auth = &gwmodels.UpstreamAuth{
				Type:   gwutil.StrAsStrPointer(gwmodels.AuthTypeAPIKey),
				Header: gwutil.StrAsStrPointer(header),
				Value:  &key.APIKey,
			}
		}
		out = append(out, ap)
	}
	return out, minted, nil
}

// mintedKeyName is the name of a new key the proxy whose keys are named base gets on an additional provider.
func mintedKeyName(base string) string {
	return base + "-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
}

func additionalProvider(list []gwmodels.LLMProxyAdditionalProvider, providerUUID string) *gwmodels.LLMProxyAdditionalProvider {
	for i := range list {
		if list[i].ProviderUUID == providerUUID {
			return &list[i]
		}
	}
	return nil
}

// applyRouting resolves envMapping's routing for a proxy whose primary is primary and sets the proxy's additional
// providers and routing. existing is the proxy's current additional providers, whose keys are kept.
func (s *agentConfigurationService) applyRouting(
	ctx context.Context, ouID string, primary *gwmodels.LLMProvider, envMapping gwmodels.EnvModelConfigRequest,
	keyName string, existing []gwmodels.LLMProxyAdditionalProvider, cfg *gwmodels.LLMProxyConfig,
) ([]providerKeyRef, error) {
	providers, routing, err := s.resolveRouting(ctx, ouID, primary, envMapping.Routing)
	if err != nil {
		return nil, err
	}
	additional, minted, err := s.buildAdditionalProviders(ctx, ouID, keyName, providers, existing)
	if err != nil {
		return minted, err
	}
	cfg.AdditionalProviders = additional
	cfg.Routing = routing
	return minted, nil
}

// requireAdditionalOnGateway refuses a proxy whose additional providers are not all deployed on the gateway the
// proxy is placed on: the gateway calls them through their own routes there.
func (s *agentConfigurationService) requireAdditionalOnGateway(
	ctx context.Context, ouID string, gatewayUUID uuid.UUID, cfg gwmodels.LLMProxyConfig,
) error {
	for _, ap := range cfg.AdditionalProviders {
		id, err := uuid.Parse(ap.ProviderUUID)
		if err != nil {
			return fmt.Errorf("invalid provider id %q: %w", ap.ProviderUUID, err)
		}
		placed, err := s.llmProxyDeploymentService.PlacedGateways(ctx, ouID, id)
		if err != nil {
			return fmt.Errorf("failed to list deployed gateways for provider %s: %w", ap.Handle, err)
		}
		if !slices.Contains(placed, gatewayUUID.String()) {
			return fmt.Errorf("%w: routing target provider %q is not deployed on the gateway that serves the primary provider",
				httpx.ErrInvalidInput, ap.Handle)
		}
	}
	return nil
}

// revokeAdditionalProviderKeys revokes, best-effort, the proxy's key on each of the providers that holds one: the
// key's own name, or keyName for a key named after the proxy handle.
func (s *agentConfigurationService) revokeAdditionalProviderKeys(
	ctx context.Context, ouID, keyName string, providers []gwmodels.LLMProxyAdditionalProvider,
) []error {
	var errs []error
	for _, ap := range providers {
		if ap.Auth == nil {
			continue
		}
		name := ap.KeyName
		if name == "" {
			name = keyName
		}
		if err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, ap.ProviderUUID, name); err != nil &&
			!errors.Is(err, gwerr.ErrLLMProviderNotFound) {
			s.logger.Warn("Failed to revoke an additional provider's API key (best-effort)",
				"providerUUID", ap.ProviderUUID, "keyName", name, "error", err)
			errs = append(errs, fmt.Errorf("revoke key %s of provider %s: %w", name, ap.Handle, err))
		}
	}
	return errs
}

// releaseDroppedProviders releases the additional providers the proxy no longer routes to: it revokes the proxy's key
// on each, then forgets those whose key is gone. A provider whose revocation fails stays recorded, and is released
// again by the next save or by deleting the configuration. It also retries the organization's pending revocations of
// deleted proxies' keys. It returns what failed.
func (s *agentConfigurationService) releaseDroppedProviders(
	ctx context.Context, ouID, proxyHandle string, proxyUUID uuid.UUID,
) []error {
	if proxyUUID == uuid.Nil {
		return nil
	}
	marked, err := s.llmProxyService.MarkDroppedAdditionalProviders(ctx, ouID, proxyUUID)
	if err != nil {
		s.logger.Warn("Failed to release the providers a proxy no longer routes to",
			"proxyHandle", proxyHandle, "error", err)
		return []error{fmt.Errorf("release the dropped providers of proxy %s: %w", proxyHandle, err)}
	}
	var errs []error
	revoked := make([]gwmodels.LLMProxyProvider, 0, len(marked))
	for _, row := range marked {
		if row.KeyName != "" {
			err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, row.ProviderUUID.String(), row.KeyName)
			if err != nil && !errors.Is(err, gwerr.ErrLLMProviderNotFound) {
				s.logger.Warn("Failed to revoke a dropped provider's key; the next release retries it",
					"providerUUID", row.ProviderUUID, "keyName", row.KeyName, "error", err)
				errs = append(errs, fmt.Errorf("revoke key %s of provider %s: %w", row.KeyName, row.ProviderUUID, err))
				continue
			}
		}
		revoked = append(revoked, row)
	}
	if len(revoked) > 0 {
		if err := s.llmProxyService.ForgetAdditionalProviders(ctx, ouID, proxyUUID, revoked); err != nil {
			s.logger.Warn("Failed to forget released providers; the next release retries it",
				"proxyHandle", proxyHandle, "error", err)
			errs = append(errs, fmt.Errorf("forget the released providers of proxy %s: %w", proxyHandle, err))
		}
	}
	// Pending keys of deleted proxies, and proxies whose retirement failed, are retried here too, but don't fail
	// this proxy's release.
	s.revokePendingProviderKeys(ctx, ouID)
	s.retireAbandonedProxies(ctx, ouID)
	return errs
}

// retirementGrace is how old a recorded retirement must be before a later save retries it: long enough that the
// update which recorded it has finished, and retires it itself unless that update rolled back.
const retirementGrace = 15 * time.Minute

// retireProxy retires a proxy an agent configuration stopped using: it records and revokes the proxy's provider keys,
// undeploys the proxy, deletes it, and forgets its retirement. A proxy a configuration uses again (after a rolled-back
// update) is kept and its retirement forgotten. On a failure the retirement stays, and a later save retries it. It
// returns what failed.
func (s *agentConfigurationService) retireProxy(ctx context.Context, ouID, proxyHandle string, proxyUUID uuid.UUID) []error {
	if proxyUUID == uuid.Nil {
		return nil
	}
	mapped, err := s.llmProxyService.IsMapped(ctx, proxyUUID)
	if err != nil {
		return []error{err}
	}
	if !mapped {
		failed, err := s.retireProxyKeys(ctx, ouID, proxyHandle, proxyUUID)
		if err != nil {
			return []error{err}
		}
		var errs []error
		if failed > 0 {
			// The keys stay pending, so the proxy can go.
			errs = append(errs, fmt.Errorf("%d provider keys of proxy %s are still to be revoked", failed, proxyHandle))
		}
		// The proxy is still placed; undeploy it first, as deleting a configuration does.
		if err := s.llmProxyDeploymentService.UndeployEverywhere(ctx, proxyHandle, ouID); err != nil &&
			!errors.Is(err, gwerr.ErrLLMProxyNotFound) {
			s.logger.Error("Failed to undeploy a retired proxy; a later save retries it", "proxyHandle", proxyHandle, "error", err)
			return append(errs, fmt.Errorf("undeploy proxy %s: %w", proxyHandle, err))
		}
		if err := s.llmProxyService.Delete(ctx, proxyHandle, ouID, s.llmProxyDeploymentService); err != nil &&
			!errors.Is(err, gwerr.ErrLLMProxyNotFound) {
			s.logger.Error("Failed to delete a retired proxy; a later save retries it", "proxyHandle", proxyHandle, "error", err)
			return append(errs, fmt.Errorf("delete proxy %s: %w", proxyHandle, err))
		}
		if err := s.llmProxyService.ForgetRetirement(ctx, proxyUUID); err != nil {
			return append(errs, err)
		}
		return errs
	}
	s.logger.Info("A proxy to retire is in use again; keeping it", "proxyHandle", proxyHandle)
	if err := s.llmProxyService.ForgetRetirement(ctx, proxyUUID); err != nil {
		return []error{err}
	}
	return nil
}

// retireAbandonedProxies retries the organization's retirements an update recorded but did not complete.
func (s *agentConfigurationService) retireAbandonedProxies(ctx context.Context, ouID string) {
	retirements, err := s.llmProxyService.Retirements(ctx, ouID, time.Now().Add(-retirementGrace))
	if err != nil {
		s.logger.Warn("Failed to list proxy retirements", "error", err)
		return
	}
	for _, r := range retirements {
		s.retireProxy(ctx, ouID, r.ProxyHandle, r.ProxyUUID)
	}
}

// retireProxyKeys records each key the proxy holds on an additional provider as a pending revocation, then revokes
// the organization's pending keys. Call it before deleting the proxy: a key whose revocation fails stays recorded,
// and a later save retries it. It returns an error only when the keys could not be recorded, and the proxy, which
// still records them, must then be kept.
func (s *agentConfigurationService) retireProxyKeys(ctx context.Context, ouID, proxyHandle string, proxyUUID uuid.UUID) (int, error) {
	if proxyUUID == uuid.Nil {
		return 0, nil
	}
	if err := s.llmProxyService.RecordKeyRevocations(ctx, ouID, proxyUUID, proxyHandle); err != nil {
		s.logger.Error("Failed to record a proxy's provider keys for revocation; keeping the proxy",
			"proxyHandle", proxyHandle, "error", err)
		return 0, fmt.Errorf("record the provider keys of proxy %s: %w", proxyHandle, err)
	}
	return len(s.revokePendingProviderKeys(ctx, ouID)), nil
}

// revokePendingProviderKeys revokes the keys of deleted proxies still pending in the organization, and forgets each
// one revoked. It returns what failed; a failed key stays pending for the next call.
func (s *agentConfigurationService) revokePendingProviderKeys(ctx context.Context, ouID string) []error {
	pending, err := s.llmProxyService.PendingKeyRevocations(ctx, ouID)
	if err != nil {
		s.logger.Warn("Failed to list pending provider key revocations", "error", err)
		return []error{err}
	}
	var errs []error
	for _, p := range pending {
		err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, p.ProviderUUID.String(), p.KeyName)
		if err != nil && !errors.Is(err, gwerr.ErrLLMProviderNotFound) {
			s.logger.Warn("Failed to revoke a deleted proxy's provider key; a later save retries it",
				"providerUUID", p.ProviderUUID, "keyName", p.KeyName, "error", err)
			errs = append(errs, fmt.Errorf("revoke key %s of provider %s: %w", p.KeyName, p.ProviderUUID, err))
			continue
		}
		if err := s.llmProxyService.ForgetKeyRevocation(ctx, p.ProviderUUID, p.KeyName); err != nil {
			s.logger.Warn("Failed to forget a revoked provider key", "keyName", p.KeyName, "error", err)
			errs = append(errs, err)
		}
	}
	return errs
}

// revokeRollbackProviderKeys revokes, best-effort, keys minted by an operation that is being rolled back.
func (s *agentConfigurationService) revokeRollbackProviderKeys(ctx context.Context, ouID string, keys []providerKeyRef) {
	for _, k := range keys {
		if err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, k.providerUUID, k.keyID); err != nil {
			s.logger.Error("Failed to revoke additional provider API key during rollback",
				"providerUUID", k.providerUUID, "apiKeyID", k.keyID, "error", err)
		}
	}
}

// routingResponse names a proxy's stored routing by provider handle. primaryHandle and primaryUUID are the proxy's
// primary provider's.
func routingResponse(primaryHandle, primaryUUID string, cfg gwmodels.LLMProxyConfig) *gwmodels.LLMRoutingConfig {
	if cfg.Routing == nil {
		return nil
	}
	out := &gwmodels.LLMRoutingConfig{Strategy: cfg.Routing.Strategy, SuspendDuration: cfg.Routing.SuspendDuration}
	for _, t := range cfg.Routing.Targets {
		handle := primaryHandle
		if t.ProviderUUID != primaryUUID {
			if ap := additionalProvider(cfg.AdditionalProviders, t.ProviderUUID); ap != nil {
				handle = ap.Handle
			}
		}
		target := gwmodels.LLMRoutingTarget{ProviderName: handle, Model: t.Model}
		if t.Weight > 0 {
			w := t.Weight
			target.Weight = &w
		}
		out.Targets = append(out.Targets, target)
	}
	return out
}
