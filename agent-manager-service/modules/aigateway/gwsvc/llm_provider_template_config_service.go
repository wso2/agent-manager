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

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/resources"
)

// LLMProviderTemplateConfigService serves the gateway settings of the core's
// LLM provider templates: the module's own for the built-in templates, which
// are read-only, and the organization's for its own templates.
type LLMProviderTemplateConfigService struct {
	repo  gwrepo.LLMProviderTemplateConfigRepository
	core  modkit.CoreAPI
	guard *ImportGuard
}

// WithImportGuard makes Put refuse a template that a gateway manages.
func (s *LLMProviderTemplateConfigService) WithImportGuard(g *ImportGuard) *LLMProviderTemplateConfigService {
	s.guard = g
	return s
}

// NewLLMProviderTemplateConfigService creates the template settings service.
func NewLLMProviderTemplateConfigService(repo gwrepo.LLMProviderTemplateConfigRepository, core modkit.CoreAPI) *LLMProviderTemplateConfigService {
	return &LLMProviderTemplateConfigService{repo: repo, core: core}
}

// template is the core's template, or ErrLLMProviderTemplateNotFound.
func (s *LLMProviderTemplateConfigService) template(ctx context.Context, ouID, handle string) (modkit.LLMProviderTemplate, error) {
	t, err := s.core.GetLLMProviderTemplate(ctx, ouID, handle)
	if errors.Is(err, modkit.ErrNotFound) {
		return t, gwerr.ErrLLMProviderTemplateNotFound
	}
	if err != nil {
		return t, fmt.Errorf("failed to read the LLM provider template: %w", err)
	}
	return t, nil
}

// Get is the template's gateway settings.
func (s *LLMProviderTemplateConfigService) Get(ctx context.Context, ouID, handle string) (gwmodels.TokenExtraction, error) {
	t, err := s.template(ctx, ouID, handle)
	if err != nil {
		return gwmodels.TokenExtraction{}, err
	}
	if t.BuiltIn {
		cfg, _ := resources.BuiltInTokenExtraction(handle)
		return cfg, nil
	}
	return s.repo.Get(ouID, handle)
}

// Put replaces the gateway settings of one of the organization's templates.
func (s *LLMProviderTemplateConfigService) Put(ctx context.Context, ouID, handle string, cfg gwmodels.TokenExtraction) (gwmodels.TokenExtraction, error) {
	// The template is found before the guard runs: one that exists unclaimed is a user's, which no import can take.
	t, err := s.template(ctx, ouID, handle)
	if err != nil {
		return gwmodels.TokenExtraction{}, err
	}
	if t.BuiltIn {
		return gwmodels.TokenExtraction{}, gwerr.ErrSystemTemplateImmutable
	}
	if s.guard != nil {
		if err := s.guard.RequireTemplateEditable(ctx, ouID, handle); err != nil {
			return gwmodels.TokenExtraction{}, err
		}
	}
	if err := s.repo.Put(ouID, handle, cfg); err != nil {
		return gwmodels.TokenExtraction{}, fmt.Errorf("failed to store the template's gateway settings: %w", err)
	}
	return cfg, nil
}
