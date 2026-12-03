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

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

const (
	// proxyProjectAnnotation names the project a gateway's proxy belongs to.
	proxyProjectAnnotation = "gateway.api-platform.wso2.com/project-id"
	// proxyProjectLabel is the older, label form of proxyProjectAnnotation.
	proxyProjectLabel = "project-id"
)

// proxyImportDoc is a pushed LLM proxy; unlike LLMProxyDeploymentYAML its metadata carries the project.
type proxyImportDoc struct {
	ApiVersion string                 `json:"apiVersion"`
	Kind       string                 `json:"kind"`
	Metadata   proxyImportMetadata    `json:"metadata"`
	Spec       LLMProxyDeploymentSpec `json:"spec"`
}

type proxyImportMetadata struct {
	Name        string            `json:"name"`
	Annotations map[string]string `json:"annotations,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
}

// proxyImporter keeps a gateway's LLM proxies as proxies of the organization. The gateway runs each one, so it is
// recorded as deployed there and AMP never renders it.
type proxyImporter struct {
	proxies   gwrepo.LLMProxyRepository
	providers gwrepo.LLMProviderRepository
	artifacts gwrepo.ArtifactRepository
	core      modkit.CoreAPI
}

func (i *proxyImporter) artifactKind() string { return gwmodels.KindLLMProxy }

// deployed is the existing proxy: its status rows on every gateway date the working copy.
func (i *proxyImporter) deployed(_ context.Context, _ *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error) {
	if in.Existing == nil {
		return gwmodels.ArtifactRef{}, false, nil
	}
	return proxyRef(in.OUID, in.Existing.UUID, in.Existing.Handle), true, nil
}

// apply creates the proxy, or updates an import a newer push describes. Otherwise it writes nothing, and only the
// gateway's deployment is recorded.
func (i *proxyImporter) apply(ctx context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	var doc proxyImportDoc
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutput{}, newItemError("configuration is not a valid %s", kindLLMProxy)
	}
	spec := doc.Spec
	if spec.DisplayName == "" || spec.Version == "" || spec.Provider.ID == "" {
		return importOutput{}, newItemError("%s needs a displayName, a version and a provider", kindLLMProxy)
	}
	projectID, err := i.resolveProject(ctx, in.OUID, doc.Metadata)
	if err != nil {
		return importOutput{}, err
	}
	provider, err := i.providers.WithTx(tx).GetByHandle(spec.Provider.ID, in.OUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return importOutput{}, newItemError("LLM provider %q does not exist in Agent Manager", spec.Provider.ID)
	}
	if err != nil {
		return importOutput{}, fmt.Errorf("failed to get provider: %w", err)
	}

	repo := i.proxies.WithTx(tx)
	var proxy *gwmodels.LLMProxy
	if in.Existing == nil {
		proxy, err = i.create(ctx, tx, repo, in, spec, projectID, provider.UUID)
	} else {
		proxy, err = i.existing(ctx, tx, repo, in, spec, projectID, provider.UUID)
	}
	if err != nil {
		return importOutput{}, err
	}

	// The stored credential is sealed, so the deployment holds its reference, never the pushed value.
	content, err := withSealedAuth(in.Config, proxy.Configuration.UpstreamAuth, "spec", "provider", "auth")
	if err != nil {
		return importOutput{}, fmt.Errorf("failed to encode proxy content: %w", err)
	}
	return importOutput{Deployed: proxyRef(in.OUID, proxy.UUID, in.Handle), Content: content}, nil
}

// create stores a new proxy and marks it imported.
func (i *proxyImporter) create(
	ctx context.Context, tx *gorm.DB, repo gwrepo.LLMProxyRepository, in importInput, spec LLMProxyDeploymentSpec,
	projectID, providerID uuid.UUID,
) (*gwmodels.LLMProxy, error) {
	if err := i.checkNameVersion(tx, in, spec, nil); err != nil {
		return nil, err
	}
	proxy := pushedProxy(spec, projectID, providerID)
	proxy.CreatedBy = importedBy
	if err := repo.Create(ctx, proxy, in.Handle, spec.DisplayName, spec.Version, in.OUID); err != nil {
		return nil, fmt.Errorf("failed to create proxy: %w", err)
	}
	if err := i.artifacts.MarkImported(tx, in.OUID, proxy.UUID); err != nil {
		return nil, fmt.Errorf("failed to mark proxy imported: %w", err)
	}
	return proxy, nil
}

// existing returns the stored proxy, after writing the push over it when in.Mode allows. The proxy stays in its
// project, and AMP's description and OpenAPI stay.
func (i *proxyImporter) existing(
	ctx context.Context, tx *gorm.DB, repo gwrepo.LLMProxyRepository, in importInput, spec LLMProxyDeploymentSpec,
	projectID, providerID uuid.UUID,
) (*gwmodels.LLMProxy, error) {
	stored, err := repo.GetByIDCtx(ctx, in.Handle, in.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to get proxy: %w", err)
	}
	if stored.ProjectUUID != projectID {
		return nil, newItemError("LLM proxy %q belongs to another project", in.Handle)
	}
	if in.Mode != writeFullMetadata {
		return stored, nil
	}
	if err := i.checkNameVersion(tx, in, spec, &in.Existing.UUID); err != nil {
		return nil, err
	}
	proxy := pushedProxy(spec, projectID, providerID)
	proxy.UUID, proxy.CreatedBy = stored.UUID, stored.CreatedBy
	proxy.Description, proxy.OpenAPISpec = stored.Description, stored.OpenAPISpec
	if err := repo.Update(proxy, in.Handle, in.OUID); err != nil {
		return nil, fmt.Errorf("failed to update proxy: %w", err)
	}
	return proxy, nil
}

// checkNameVersion refuses a name and version no other artifact of the organization may hold, which the artifacts
// table's unique key would otherwise reject.
func (i *proxyImporter) checkNameVersion(tx *gorm.DB, in importInput, spec LLMProxyDeploymentSpec, self *uuid.UUID) error {
	taken, err := i.artifacts.WithTx(tx).NameVersionTaken(in.OUID, spec.DisplayName, spec.Version, self)
	if err != nil {
		return err
	}
	if taken {
		return newItemError("an artifact named %q version %q already exists in Agent Manager", spec.DisplayName, spec.Version)
	}
	return nil
}

// pushedProxy is the proxy a pushed spec describes.
func pushedProxy(spec LLMProxyDeploymentSpec, projectID, providerID uuid.UUID) *gwmodels.LLMProxy {
	proxy := &gwmodels.LLMProxy{
		ProjectUUID: projectID, ProviderUUID: providerID,
		Configuration: gwmodels.LLMProxyConfig{
			Name: spec.DisplayName, Version: spec.Version, Provider: providerID.String(),
			UpstreamAuth: spec.Provider.Auth, Resilience: spec.Resilience,
		},
	}
	proxy.Configuration.Security, proxy.Configuration.Policies = importedLLMSecurity(spec.Security, spec.Policies)
	if spec.Context != "" {
		proxy.Configuration.Context = &spec.Context
	}
	if spec.VHost != "" {
		proxy.Configuration.Vhost = &spec.VHost
	}
	return proxy
}

// resolveProject finds the project the proxy's metadata names, by id when the value is a UUID and by name otherwise.
func (i *proxyImporter) resolveProject(ctx context.Context, ouID string, meta proxyImportMetadata) (uuid.UUID, error) {
	ref := meta.Annotations[proxyProjectAnnotation]
	if ref == "" {
		ref = meta.Labels[proxyProjectLabel]
	}
	if ref == "" {
		return uuid.Nil, newItemError("%s needs a project", kindLLMProxy)
	}
	var (
		project modkit.Project
		err     error
	)
	if _, parseErr := uuid.Parse(ref); parseErr == nil {
		project, err = i.core.GetProject(ctx, ouID, ref)
	} else {
		project, err = i.core.GetProjectByName(ctx, ouID, ref)
	}
	if err != nil {
		if errors.Is(err, modkit.ErrNotFound) {
			return uuid.Nil, newItemError("project %q does not exist in Agent Manager", ref)
		}
		return uuid.Nil, fmt.Errorf("failed to get project: %w", err)
	}
	id, err := uuid.Parse(project.ID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("project id is not a UUID: %w", err)
	}
	return id, nil
}

func proxyRef(ouID string, id uuid.UUID, handle string) gwmodels.ArtifactRef {
	return gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: id, Kind: gwmodels.KindLLMProxy, Handle: handle}
}
