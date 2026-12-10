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
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// validateProviderExposure checks a provider's exposure and, for a provider with its own route, that its context
// is not the one every gateway's default model endpoint serves.
func validateProviderExposure(c gwmodels.LLMProviderConfig) error {
	switch c.Exposure {
	case "", gwmodels.LLMProviderExposureRoute:
		if c.Context != nil && IsReservedModelContext(*c.Context) {
			return fmt.Errorf("%w: %w", httpx.ErrInvalidInput, gwerr.ErrModelEndpointReserved)
		}
		return nil
	case gwmodels.LLMProviderExposureNone:
		return nil
	default:
		return fmt.Errorf("%w: %w", httpx.ErrInvalidInput, gwerr.ErrLLMProviderInvalidExposure)
	}
}

// checkExposureChange refuses making a provider models only while LLM proxies use its route.
func (s *LLMProviderService) checkExposureChange(ctx context.Context, existing *gwmodels.LLMProvider, next gwmodels.LLMProviderConfig) error {
	if next.ExposureOrDefault() != gwmodels.LLMProviderExposureNone ||
		existing.Configuration.ExposureOrDefault() == gwmodels.LLMProviderExposureNone {
		return nil
	}
	used, err := s.providerRepo.HasAssociatedProxies(ctx, existing.UUID)
	if err != nil {
		return fmt.Errorf("failed to check associated proxies: %w", err)
	}
	if used {
		return gwerr.ErrLLMProviderExposureInUse
	}
	return nil
}

// modelsUsing refuses removing a provider from service while Models target it.
func (s *LLMProviderService) modelsUsing(ctx context.Context, ouID string, providerID uuid.UUID) error {
	if s.db == nil {
		return nil
	}
	handles, err := gwrepo.NewModelRepo(s.db).ModelsUsingProvider(ctx, ouID, providerID)
	if err != nil {
		return err
	}
	if len(handles) > 0 {
		return fmt.Errorf("%w: %s", gwerr.ErrLLMProviderUsedByModels, strings.Join(handles, ", "))
	}
	return nil
}

// refuseModelsOnly refuses a route use of a provider (an LLM proxy, an agent's LLM configuration, an API key) when
// the provider is models only.
func refuseModelsOnly(provider *gwmodels.LLMProvider) error {
	if provider != nil && provider.Configuration.ExposureOrDefault() == gwmodels.LLMProviderExposureNone {
		return gwerr.ErrLLMProviderModelsOnly
	}
	return nil
}
