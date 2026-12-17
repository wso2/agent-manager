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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// The gateway events about an organization's own LLM provider templates. Each names the template by handle; on
// created and updated the gateway fetches it from GET /api/internal/v1/llm-provider-templates/{handle}, and on
// deleted it drops its copy when nothing it serves uses the template.
const (
	LLMProviderTemplateCreatedEvent = "llmprovidertemplate.created"
	LLMProviderTemplateUpdatedEvent = "llmprovidertemplate.updated"
	LLMProviderTemplateDeletedEvent = "llmprovidertemplate.deleted"
)

var llmProviderTemplateEventActions = map[string]string{
	LLMProviderTemplateCreatedEvent: "CREATE",
	LLMProviderTemplateUpdatedEvent: "UPDATE",
	LLMProviderTemplateDeletedEvent: "DELETE",
}

// llmProviderTemplateEntityID is the entity a template's events are stored under. It is prefixed so a template
// handle never shares an entity with a provider or proxy, whose events would otherwise replace it on a catch-up.
func llmProviderTemplateEntityID(handle string) string {
	return "llmprovidertemplate:" + handle
}

// NewLLMProviderTemplateEvent builds the gateway event that tells a gateway a template changed.
func NewLLMProviderTemplateEvent(eventType, handle string) eventhub.Event {
	return eventhub.NewGatewayEvent(eventType, llmProviderTemplateEventActions[eventType],
		llmProviderTemplateEntityID(handle), &gwmodels.LLMProviderTemplateEvent{TemplateHandle: handle})
}

// BroadcastLLMProviderTemplateEvent tells a gateway that a template was created, updated or deleted (an
// LLMProviderTemplate*Event type).
func (s *GatewayEventsService) BroadcastLLMProviderTemplateEvent(gatewayID, eventType, templateHandle string) error {
	return s.broadcastEvent(gatewayID, eventType, llmProviderTemplateEventActions[eventType],
		llmProviderTemplateEntityID(templateHandle), &gwmodels.LLMProviderTemplateEvent{TemplateHandle: templateHandle})
}

// LLMProviderTemplateNotifier tells an organization's gateways that one of its templates changed.
type LLMProviderTemplateNotifier struct {
	gateways gwrepo.GatewayRepository
	events   *GatewayEventsService
}

// NewLLMProviderTemplateNotifier creates the notifier.
func NewLLMProviderTemplateNotifier(gateways gwrepo.GatewayRepository, events *GatewayEventsService) *LLMProviderTemplateNotifier {
	return &LLMProviderTemplateNotifier{gateways: gateways, events: events}
}

// Notify sends eventType for the template to every gateway of the organization. A gateway that gets it twice
// fetches the template twice and changes nothing the second time, so a caller may retry the whole send; the error
// names each gateway the event did not reach.
func (n *LLMProviderTemplateNotifier) Notify(ctx context.Context, ouID, eventType, handle string) error {
	gateways, err := n.gateways.GetByOrganizationID(ctx, ouID)
	if err != nil {
		return fmt.Errorf("failed to list the gateways for an LLM provider template event: %w", err)
	}
	var failed []error
	for _, gw := range gateways {
		if err := n.events.BroadcastLLMProviderTemplateEvent(gw.UUID.String(), eventType, handle); err != nil {
			failed = append(failed, fmt.Errorf("gateway %s: %w", gw.UUID, err))
		}
	}
	return errors.Join(failed...)
}
