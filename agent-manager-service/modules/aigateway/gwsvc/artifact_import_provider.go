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

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// providerImporter keeps a gateway's LLM providers as providers of the organization. The gateway still runs each one,
// so it is recorded as deployed there and AMP never renders it.
type providerImporter struct {
	providers gwrepo.LLMProviderRepository
	templates *LLMProviderTemplateService
	artifacts gwrepo.ArtifactRepository
}

func newProviderImporter(
	providers gwrepo.LLMProviderRepository, templates *LLMProviderTemplateService, artifacts gwrepo.ArtifactRepository,
) kindImporter {
	return &providerImporter{providers: providers, templates: templates, artifacts: artifacts}
}

func (i *providerImporter) artifactKind() string { return gwmodels.KindLLMProvider }

func (i *providerImporter) apply(ctx context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	var doc LLMProviderDeploymentYAML
	if err := json.Unmarshal(in.Config, &doc); err != nil {
		return importOutput{}, newItemError("configuration is not a valid %s", kindLLMProvider)
	}
	spec := doc.Spec
	if spec.DisplayName == "" || spec.Version == "" {
		return importOutput{}, newItemError("%s needs a displayName and a version", kindLLMProvider)
	}
	if _, err := resolveLLMTemplate(i.templates.templateStore, i.templates.templateRepo.WithTx(tx), spec.Template, in.OUID); err != nil {
		if errors.Is(err, gwerr.ErrLLMProviderTemplateNotFound) {
			return importOutput{}, newItemError("LLM provider template %q does not exist in Agent Manager", spec.Template)
		}
		return importOutput{}, err
	}
	if err := checkNameVersion(i.artifacts.WithTx(tx), in, spec.DisplayName, spec.Version); err != nil {
		return importOutput{}, err
	}

	provider := &gwmodels.LLMProvider{
		TemplateHandle: spec.Template,
		CreatedBy:      importedBy,
		Configuration: gwmodels.LLMProviderConfig{
			Handle: in.Handle, Name: spec.DisplayName, Version: spec.Version, Template: spec.Template,
			Upstream:   &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: spec.Upstream.URL, Ref: spec.Upstream.Ref, Auth: spec.Upstream.Auth}},
			Resilience: spec.Resilience, AccessControl: spec.AccessControl, RateLimiting: spec.RateLimiting,
			Policies: spec.Policies, Security: spec.Security,
		},
	}
	if spec.Context != "" {
		provider.Configuration.Context = &spec.Context
	}
	if spec.VHost != "" {
		provider.Configuration.VHost = &spec.VHost
	}

	repo := i.providers.WithTx(tx)
	if in.Record == nil {
		if err := repo.Create(tx, provider, in.Handle, spec.DisplayName, spec.Version, in.OUID); err != nil {
			return importOutput{}, fmt.Errorf("failed to create provider: %w", err)
		}
	} else {
		// The push carries only the runtime, so the fields AMP owns keep their stored values.
		stored, err := repo.GetByUUID(in.Record.TargetID.String(), in.OUID)
		if err != nil {
			return importOutput{}, fmt.Errorf("failed to get provider: %w", err)
		}
		provider.UUID = in.Record.TargetID
		provider.Description, provider.OpenAPISpec, provider.ModelList = stored.Description, stored.OpenAPISpec, stored.ModelList
		if err := repo.Update(ctx, provider, provider.UUID.String(), in.OUID); err != nil {
			return importOutput{}, fmt.Errorf("failed to update provider: %w", err)
		}
	}

	// The repository sealed the credential into the vault, so the content carries only its reference.
	doc.Spec.Upstream.Auth = provider.Configuration.Upstream.Main.Auth
	content, err := json.Marshal(doc)
	if err != nil {
		return importOutput{}, fmt.Errorf("failed to encode provider content: %w", err)
	}
	return importOutput{
		ArtifactID: &provider.UUID, DeployedArtifactID: &provider.UUID, DeployedKind: gwmodels.KindLLMProvider,
		DeployedHandle: in.Handle, Content: content,
	}, nil
}

// remove writes nothing: the status row goes UNDEPLOYED while the provider and its record stay.
func (i *providerImporter) remove(context.Context, *gorm.DB, importInput) error { return nil }
