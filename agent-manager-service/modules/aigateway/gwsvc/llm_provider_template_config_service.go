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
	"log/slog"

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
	repo     gwrepo.LLMProviderTemplateConfigRepository
	core     modkit.CoreAPI
	guard    *ImportGuard
	notifier *LLMProviderTemplateNotifier
}

// WithNotifier makes Put tell the organization's gateways that the template changed.
func (s *LLMProviderTemplateConfigService) WithNotifier(n *LLMProviderTemplateNotifier) *LLMProviderTemplateConfigService {
	s.notifier = n
	return s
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
	// The gateways render the token settings into the template they fetch, so they fetch it again. The settings are
	// saved whatever happens here: a gateway that misses the event gets the template before its next deploy of a
	// provider on it, or on its next full sync.
	if s.notifier != nil {
		if err := s.notifier.Notify(ctx, ouID, LLMProviderTemplateUpdatedEvent, handle); err != nil {
			slog.WarnContext(ctx, "Failed to tell the gateways about an LLM provider template's new gateway settings",
				"templateHandle", handle, "error", err)
		}
	}
	return cfg, nil
}

// Manifest is one of the organization's own templates as the gateway's LlmProviderTemplate resource. A built-in
// template is ErrLLMProviderTemplateNotFound: the gateway ships it.
func (s *LLMProviderTemplateConfigService) Manifest(ctx context.Context, ouID, handle string) (string, error) {
	t, err := s.template(ctx, ouID, handle)
	if err != nil {
		return "", err
	}
	if t.BuiltIn {
		return "", gwerr.ErrLLMProviderTemplateNotFound
	}
	cfg, err := s.repo.Get(ouID, handle)
	if err != nil {
		return "", fmt.Errorf("failed to read the template's gateway settings: %w", err)
	}
	return RenderLLMProviderTemplate(t, cfg)
}
