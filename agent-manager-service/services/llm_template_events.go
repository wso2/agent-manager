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

package services

import (
	"github.com/wso2/agent-manager/agent-manager-service/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// The gateway events about an organization's custom LLM provider templates. Each names the template by handle;
// on created and updated the gateway fetches it from GET /api/internal/v1/llm-provider-templates/{handle}.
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

// NewLLMProviderTemplateEvent builds the gateway event that tells a gateway a custom template changed.
func NewLLMProviderTemplateEvent(eventType, handle string) eventhub.Event {
	return eventhub.NewGatewayEvent(eventType, llmProviderTemplateEventActions[eventType],
		llmProviderTemplateEntityID(handle), &models.LLMProviderTemplateEvent{TemplateHandle: handle})
}
