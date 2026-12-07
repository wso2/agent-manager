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
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// providerImporter keeps a gateway's LLM providers as providers of the organization. The gateway runs each one, so
// it is recorded as deployed there and AMP never renders it.
type providerImporter struct {
	providers  gwrepo.LLMProviderRepository
	templates  *LLMProviderTemplateService
	artifacts  gwrepo.ArtifactRepository
	dependents providerDependents
}

// providerDependents sync the proxies AMP provisioned over a provider to its API-key settings.
type providerDependents struct {
	providers   *LLMProviderService
	proxies     *LLMProxyService
	deployments *LLMProxyDeploymentService
}

// sync is the sync of the proxies over provider, or nil when there is nothing to sync them with.
func (d providerDependents) sync(provider *gwmodels.LLMProvider, ouID string) func(context.Context) {
	if d.providers == nil {
		return nil
	}
	return func(ctx context.Context) {
		if err := d.providers.SyncDependentProxyAuthHeaders(ctx, provider, ouID, d.proxies, d.deployments); err != nil {
			logger.GetLogger(ctx).Error("Failed to sync the proxies over an imported provider", "ouID", ouID,
				"providerUUID", provider.UUID, "error", err)
		}
	}
}

func (i *providerImporter) artifactKind() string { return gwmodels.KindLLMProvider }

// deployed is the existing provider: its status rows on every gateway date the working copy.
func (i *providerImporter) deployed(_ context.Context, _ *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error) {
	if in.Existing == nil {
		return gwmodels.ArtifactRef{}, false, nil
	}
	return providerRef(in.OUID, in.Existing.UUID, in.Existing.Handle), true, nil
}

// apply creates the provider, or updates an import a newer push describes. Otherwise it writes nothing, and only the
// gateway's deployment is recorded.
func (i *providerImporter) apply(ctx context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	var doc LLMProviderDeploymentYAML
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutput{}, newItemError("configuration is not a valid %s", kindLLMProvider)
	}
	spec := doc.Spec
	if spec.DisplayName == "" || spec.Version == "" {
		return importOutput{}, newItemError("%s needs a displayName and a version", kindLLMProvider)
	}

	repo := i.providers.WithTx(tx)
	var (
		provider    *gwmodels.LLMProvider
		afterCommit func(context.Context)
		err         error
	)
	switch {
	case in.Existing == nil:
		provider, err = i.create(tx, repo, in, spec)
	case in.Mode == writeFullMetadata:
		provider, afterCommit, err = i.update(ctx, tx, repo, in, spec)
	default:
		if provider, err = repo.GetByUUID(in.Existing.UUID.String(), in.OUID); err != nil {
			err = fmt.Errorf("failed to get provider: %w", err)
		}
	}
	if err != nil {
		return importOutput{}, err
	}

	// The stored credential is sealed, so the deployment holds its reference, never the pushed value.
	content, err := withSealedAuth(in.Config, upstreamAuth(provider), "spec", "upstream", "auth")
	if err != nil {
		return importOutput{}, fmt.Errorf("failed to encode provider content: %w", err)
	}
	return importOutput{
		Deployed: providerRef(in.OUID, provider.UUID, in.Handle), Content: content, AfterCommit: afterCommit,
	}, nil
}

// create stores a new provider and marks it imported.
func (i *providerImporter) create(
	tx *gorm.DB, repo gwrepo.LLMProviderRepository, in importInput, spec LLMProviderDeploymentSpec,
) (*gwmodels.LLMProvider, error) {
	if err := i.validate(tx, in, spec, nil); err != nil {
		return nil, err
	}
	provider := pushedProvider(in.Handle, spec)
	provider.CreatedBy = importedBy
	if err := repo.Create(tx, provider, in.Handle, spec.DisplayName, spec.Version, in.OUID); err != nil {
		return nil, fmt.Errorf("failed to create provider: %w", err)
	}
	if err := i.artifacts.MarkImported(tx, in.OUID, provider.UUID); err != nil {
		return nil, fmt.Errorf("failed to mark provider imported: %w", err)
	}
	return provider, nil
}

// update writes the push's runtime over an import; the fields AMP owns are not written. When the push changes the API
// key the provider checks, it returns the sync of AMP's proxies over the provider, to run once the write is committed.
func (i *providerImporter) update(
	ctx context.Context, tx *gorm.DB, repo gwrepo.LLMProviderRepository, in importInput, spec LLMProviderDeploymentSpec,
) (*gwmodels.LLMProvider, func(context.Context), error) {
	if err := i.validate(tx, in, spec, &in.Existing.UUID); err != nil {
		return nil, nil, err
	}
	stored, err := repo.GetByUUID(in.Existing.UUID.String(), in.OUID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get provider: %w", err)
	}
	provider := pushedProvider(in.Handle, spec)
	provider.UUID = stored.UUID
	if err := repo.UpdateRuntime(ctx, provider, provider.UUID.String(), in.OUID); err != nil {
		return nil, nil, fmt.Errorf("failed to update provider: %w", err)
	}
	if !ProviderAuthHeadersChanged(stored, provider) {
		return provider, nil, nil
	}
	return provider, i.dependents.sync(provider, in.OUID), nil
}

// validate checks what a write stores: a template AMP knows, and a name and version no other artifact of the
// organization holds, which the artifacts table's unique key would otherwise reject.
func (i *providerImporter) validate(
	tx *gorm.DB, in importInput, spec LLMProviderDeploymentSpec, self *uuid.UUID,
) error {
	_, err := resolveLLMTemplate(i.templates.templateStore, i.templates.templateRepo.WithTx(tx), spec.Template, in.OUID)
	if errors.Is(err, gwerr.ErrLLMProviderTemplateNotFound) {
		return newItemError("LLM provider template %q does not exist in Agent Manager", spec.Template)
	}
	if err != nil {
		return err
	}
	taken, err := i.artifacts.WithTx(tx).NameVersionTaken(in.OUID, spec.DisplayName, spec.Version, self)
	if err != nil {
		return err
	}
	if taken {
		return newItemError("an artifact named %q version %q already exists in Agent Manager", spec.DisplayName, spec.Version)
	}
	return nil
}

// pushedProvider is the provider a pushed spec describes.
func pushedProvider(handle string, spec LLMProviderDeploymentSpec) *gwmodels.LLMProvider {
	provider := &gwmodels.LLMProvider{
		TemplateHandle: spec.Template,
		Configuration: gwmodels.LLMProviderConfig{
			Handle: handle, Name: spec.DisplayName, Version: spec.Version, Template: spec.Template,
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{
				URL: spec.Upstream.URL, Ref: spec.Upstream.Ref, Auth: spec.Upstream.Auth,
			}},
			Resilience: spec.Resilience, AccessControl: spec.AccessControl, RateLimiting: spec.RateLimiting,
		},
	}
	provider.Configuration.Security, provider.Configuration.Policies = importedLLMSecurity(spec.Security, spec.Policies)
	if spec.Context != "" {
		provider.Configuration.Context = &spec.Context
	}
	if spec.VHost != "" {
		provider.Configuration.VHost = &spec.VHost
	}
	return provider
}

func providerRef(ouID string, id uuid.UUID, handle string) gwmodels.ArtifactRef {
	return gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: id, Kind: gwmodels.KindLLMProvider, Handle: handle}
}

// upstreamAuth is the provider's stored main upstream auth, or nil.
func upstreamAuth(provider *gwmodels.LLMProvider) *gwmodels.UpstreamAuth {
	if up := provider.Configuration.Upstream; up != nil && up.Main != nil {
		return up.Main.Auth
	}
	return nil
}

// withSealedAuth is the configuration cfg with the value at path set to auth, or removed when auth is nil. Every
// other field stays as pushed.
func withSealedAuth(cfg json.RawMessage, auth *gwmodels.UpstreamAuth, path ...string) (json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(cfg, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		obj = map[string]json.RawMessage{}
	}
	key := path[0]
	// The typed decode matches keys in any case, so a variant here would keep the pushed credential beside the reference.
	for k := range obj {
		if k != key && strings.EqualFold(k, key) {
			return nil, newItemError("configuration has %q where %q is expected", k, key)
		}
	}
	switch {
	case len(path) > 1:
		child, ok := obj[key]
		if !ok && auth == nil {
			return json.Marshal(obj)
		}
		if !ok {
			child = json.RawMessage(`{}`)
		}
		next, err := withSealedAuth(child, auth, path[1:]...)
		if err != nil {
			return nil, err
		}
		obj[key] = next
	case auth == nil:
		delete(obj, key)
	default:
		raw, err := json.Marshal(auth)
		if err != nil {
			return nil, err
		}
		obj[key] = raw
	}
	return json.Marshal(obj)
}
