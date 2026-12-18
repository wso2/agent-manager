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

package handlers

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

type LLMProviderHandler struct {
	providers services.LLMProviderService
}

func NewLLMProviderHandler(providers services.LLMProviderService) *LLMProviderHandler {
	return &LLMProviderHandler{providers: providers}
}

func (h *LLMProviderHandler) ListLLMProviders(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderResponse, int32, error) {
	return h.providers.List(ctx, ouID, limit, offset)
}

func (h *LLMProviderHandler) GetLLMProvider(ctx context.Context, ouID, handle string) (*models.LLMProviderResponse, error) {
	return h.providers.Get(ctx, ouID, handle)
}

// CreateLLMProvider calls the service the REST create calls, which sets the creator from the token.
func (h *LLMProviderHandler) CreateLLMProvider(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	return h.providers.Create(ctx, ouID, in)
}

// UpdateLLMProvider calls the service the REST update calls; the stored creator is kept.
func (h *LLMProviderHandler) UpdateLLMProvider(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	return h.providers.Update(ctx, ouID, in)
}

func (h *LLMProviderHandler) DeleteLLMProvider(ctx context.Context, ouID, handle string) error {
	return h.providers.Delete(ctx, ouID, handle)
}

// LLMProviderTemplateHandler serves the LLM provider template tools.
type LLMProviderTemplateHandler struct {
	templates services.LLMProviderTemplateService
}

func NewLLMProviderTemplateHandler(templates services.LLMProviderTemplateService) *LLMProviderTemplateHandler {
	return &LLMProviderTemplateHandler{templates: templates}
}

func (h *LLMProviderTemplateHandler) ListLLMProviderTemplates(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderTemplateResponse, int32, error) {
	return h.templates.List(ctx, ouID, limit, offset)
}

func (h *LLMProviderTemplateHandler) GetLLMProviderTemplate(ctx context.Context, ouID, handle string) (*models.LLMProviderTemplateResponse, error) {
	return h.templates.Get(ctx, ouID, handle)
}
