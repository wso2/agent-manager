// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

// proxyImporter keeps a gateway's LLM proxies as proxies of the organization. The gateway still runs each one, so it
// is recorded as deployed there and AMP never renders it.
type proxyImporter struct {
	proxies   gwrepo.LLMProxyRepository
	providers gwrepo.LLMProviderRepository
	artifacts gwrepo.ArtifactRepository
	core      modkit.CoreAPI
}

func newProxyImporter(
	proxies gwrepo.LLMProxyRepository, providers gwrepo.LLMProviderRepository, artifacts gwrepo.ArtifactRepository,
	core modkit.CoreAPI,
) kindImporter {
	return &proxyImporter{proxies: proxies, providers: providers, artifacts: artifacts, core: core}
}

func (i *proxyImporter) artifactKind() string { return gwmodels.KindLLMProxy }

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
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return importOutput{}, newItemError("LLM provider %q does not exist in Agent Manager", spec.Provider.ID)
		}
		return importOutput{}, fmt.Errorf("failed to get provider: %w", err)
	}
	repo := i.proxies.WithTx(tx)
	if err := checkNameVersion(i.artifacts.WithTx(tx), in, spec.DisplayName, spec.Version); err != nil {
		return importOutput{}, err
	}

	proxy := &gwmodels.LLMProxy{
		ProjectUUID: projectID, ProviderUUID: provider.UUID, CreatedBy: importedBy,
		Configuration: gwmodels.LLMProxyConfig{
			Name: spec.DisplayName, Version: spec.Version, Provider: provider.UUID.String(),
			UpstreamAuth: spec.Provider.Auth, Resilience: spec.Resilience, Policies: spec.Policies, Security: spec.Security,
		},
	}
	if spec.Context != "" {
		proxy.Configuration.Context = &spec.Context
	}
	if spec.VHost != "" {
		proxy.Configuration.Vhost = &spec.VHost
	}

	if in.Record == nil {
		if err := repo.Create(ctx, proxy, in.Handle, spec.DisplayName, spec.Version, in.OUID); err != nil {
			return importOutput{}, fmt.Errorf("failed to create proxy: %w", err)
		}
	} else {
		// The push carries only the runtime, so the fields AMP owns keep their stored values.
		stored, err := repo.GetByIDCtx(ctx, in.Handle, in.OUID)
		if err != nil {
			return importOutput{}, fmt.Errorf("failed to get proxy: %w", err)
		}
		proxy.UUID = in.Record.TargetID
		proxy.Description, proxy.OpenAPISpec = stored.Description, stored.OpenAPISpec
		if err := repo.Update(proxy, in.Handle, in.OUID); err != nil {
			return importOutput{}, fmt.Errorf("failed to update proxy: %w", err)
		}
	}

	// The repository sealed the credential into the vault, so the content carries only its reference.
	doc.Spec.Provider.Auth = proxy.Configuration.UpstreamAuth
	content, err := json.Marshal(doc)
	if err != nil {
		return importOutput{}, fmt.Errorf("failed to encode proxy content: %w", err)
	}
	return importOutput{
		ArtifactID: &proxy.UUID, DeployedArtifactID: &proxy.UUID, DeployedKind: gwmodels.KindLLMProxy,
		DeployedHandle: in.Handle, Content: content,
	}, nil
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

// remove writes nothing: the status row goes UNDEPLOYED while the proxy and its record stay.
func (i *proxyImporter) remove(context.Context, *gorm.DB, importInput) error { return nil }

// checkNameVersion refuses a name and version another artifact of the organization already holds, which the table's
// unique key would otherwise reject as a duplicate.
func checkNameVersion(artifacts gwrepo.ArtifactRepository, in importInput, name, version string) error {
	var except *uuid.UUID
	if in.Record != nil {
		except = &in.Record.TargetID
	}
	taken, err := artifacts.NameVersionTaken(in.OUID, name, version, except)
	if err != nil {
		return err
	}
	if taken {
		return newItemError("an artifact named %q version %q already exists in Agent Manager", name, version)
	}
	return nil
}
