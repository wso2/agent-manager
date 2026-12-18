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

package gwmcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// llmProviderRestoreAction is the action the REST restore records.
var llmProviderRestoreAction = auditAction("llm_provider_gateway:restore")

type deployLLMProviderInput struct {
	ProviderID string   `json:"provider_id"`
	Gateways   []string `json:"gateways"`
}

type providerDeploymentsInput struct {
	ProviderID string `json:"provider_id"`
	GatewayID  string `json:"gateway_id,omitempty"`
	Status     string `json:"status,omitempty"`
}

type restoreDeploymentInput struct {
	ProviderID   string `json:"provider_id"`
	DeploymentID string `json:"deployment_id"`
	GatewayID    string `json:"gateway_id"`
}

type providerRefInput struct {
	ProviderID string `json:"provider_id"`
}

type deployLLMProviderOutput struct {
	ProviderID string   `json:"provider_id"`
	Gateways   []string `json:"gateways"`
	Warnings   []string `json:"warnings,omitempty"`
}

// deploymentItem is a deployment without its rendered content or metadata.
type deploymentItem struct {
	DeploymentID     string     `json:"deployment_id"`
	GatewayID        string     `json:"gateway_id"`
	BaseDeploymentID string     `json:"base_deployment_id,omitempty"`
	Status           string     `json:"status"`
	StatusReason     string     `json:"status_reason,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        *time.Time `json:"updated_at,omitempty"`
}

type deploymentsOutput struct {
	Deployments []deploymentItem `json:"deployments"`
	Count       int              `json:"count"`
}

type consumerItem struct {
	ProxyID      string `json:"proxy_id"`
	ProxyName    string `json:"proxy_name"`
	ProjectName  string `json:"project_name"`
	ConsumerType string `json:"consumer_type"`
	ConsumerName string `json:"consumer_name"`
}

type consumersOutput struct {
	ProviderID string         `json:"provider_id"`
	Consumers  []consumerItem `json:"consumers"`
	Count      int            `json:"count"`
}

func requireProviderID(id string) (string, error) {
	if id = strings.TrimSpace(id); id == "" {
		return "", errors.New("provider_id is required. Call list_llm_providers to see valid providers")
	}
	return id, nil
}

// registerLLMProviderDeployTools registers the LLM provider placement tools, under the permissions and actions of the
// REST gateway-config, deployments and consumers routes.
func (t *Tools) registerLLMProviderDeployTools(reg Registrar) {
	addTool(reg, toolDef{
		Name: "deploy_llm_provider",
		// Destructive: an empty list undeploys the provider everywhere, breaking the agents that use it.
		Destructive: true,
		Description: "Set the AI gateways an LLM provider is deployed on: it is deployed to each gateway listed and undeployed from each one left out, " +
			"so pass the whole list (an empty list undeploys it everywhere). Call list_gateways for gateway names. Its upstream credential is left as it is. " +
			"Changing where it runs needs amp:ai_gateway:llm_provider_gateway:deploy as well.",
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Required. LLM provider `id` from list_llm_providers."),
			"gateways":    arrayProperty("Required. Gateway names (handles) from list_gateways the provider should run on.", map[string]any{"type": "string"}),
		}, []string{"provider_id", "gateways"}),
	}, gwaudit.LLMProviderUpdate, deployLLMProvider(t), gwperm.LLMProviderGatewayUpdate)

	addTool(reg, toolDef{
		Name: "get_llm_provider_deployments",
		Description: "List an LLM provider's deployments to gateways, newest first, with each one's status. " +
			"Use `deployment_id` and `gateway_id` with restore_llm_provider_deployment.",
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Required. LLM provider `id` from list_llm_providers."),
			"gateway_id":  stringProperty("Optional. Only deployments to this gateway (`id` from list_gateways)."),
			"status":      stringProperty("Optional. Only deployments with this status: DEPLOYED, UNDEPLOYED or ARCHIVED."),
		}, []string{"provider_id"}),
	}, "", getLLMProviderDeployments(t), gwperm.LLMProviderGatewayRead)

	addTool(reg, toolDef{
		Name: "restore_llm_provider_deployment",
		Description: "Roll an LLM provider back on one gateway to an earlier deployment from get_llm_provider_deployments. " +
			"The gateway serves that deployment's configuration again.",
		InputSchema: createSchema(map[string]any{
			"provider_id":   stringProperty("Required. LLM provider `id` from list_llm_providers."),
			"deployment_id": stringProperty("Required. `deployment_id` from get_llm_provider_deployments."),
			"gateway_id":    stringProperty("Required. The deployment's `gateway_id` from get_llm_provider_deployments."),
		}, []string{"provider_id", "deployment_id", "gateway_id"}),
	}, llmProviderRestoreAction, restoreLLMProviderDeployment(t), gwperm.LLMProviderGatewayDeploy)

	addTool(reg, toolDef{
		Name:        "list_llm_provider_consumers",
		Description: "List the agents that use an LLM provider, through which LLM proxy and in which project.",
		InputSchema: createSchema(map[string]any{
			"provider_id": stringProperty("Required. LLM provider `id` from list_llm_providers."),
		}, []string{"provider_id"}),
	}, "", listLLMProviderConsumers(t), gwperm.LLMProviderGatewayRead)
}

func deployLLMProvider(t *Tools) func(context.Context, deployLLMProviderInput) (any, error) {
	return func(ctx context.Context, in deployLLMProviderInput) (any, error) {
		const toolName = "deploy_llm_provider"
		providerID, err := requireProviderID(in.ProviderID)
		if err != nil {
			return nil, err
		}
		if in.Gateways == nil {
			return nil, errors.New("gateways is required: pass every gateway the provider should run on, or an empty list to undeploy it everywhere. Call list_gateways for names")
		}
		gateways := make([]string, 0, len(in.Gateways))
		for _, g := range in.Gateways {
			gateways = append(gateways, strings.TrimSpace(g))
		}
		allowChange := func() error { return requirePermission(ctx, t, toolName, gwperm.LLMProviderGatewayDeploy) }
		placement, err := t.LLMProviders.DeployLLMProvider(ctx, modkit.OrgID(ctx), providerID, gateways, allowChange)
		if err != nil {
			var refusal *toolRefusal
			if errors.As(err, &refusal) {
				return nil, refusal
			}
			if errors.Is(err, httpx.ErrInvalidInput) {
				return nil, fmt.Errorf("%s: %w. Call list_gateways for gateway names", toolName, err)
			}
			return nil, wrapToolError(toolName, err)
		}
		if placement == nil {
			return nil, fmt.Errorf("%s: provider service returned an empty response", toolName)
		}
		out := deployLLMProviderOutput{
			ProviderID: providerID, Gateways: placement.Gateways,
			Warnings: gwconv.PlacementWarnings(placement.Deployments, placement.Undeployments),
		}
		if placement.Provider != nil && placement.Provider.Configuration.Handle != "" {
			out.ProviderID = placement.Provider.Configuration.Handle
		}
		return out, nil
	}
}

func getLLMProviderDeployments(t *Tools) func(context.Context, providerDeploymentsInput) (any, error) {
	return func(ctx context.Context, in providerDeploymentsInput) (any, error) {
		providerID, err := requireProviderID(in.ProviderID)
		if err != nil {
			return nil, err
		}
		deployments, err := t.LLMProviders.GetLLMProviderDeployments(ctx, modkit.OrgID(ctx), providerID, optional(in.GatewayID), optional(in.Status))
		if err != nil {
			return nil, wrapToolError("get_llm_provider_deployments", err)
		}
		return toDeploymentsOutput(deployments), nil
	}
}

func restoreLLMProviderDeployment(t *Tools) func(context.Context, restoreDeploymentInput) (any, error) {
	return func(ctx context.Context, in restoreDeploymentInput) (any, error) {
		const toolName = "restore_llm_provider_deployment"
		providerID, err := requireProviderID(in.ProviderID)
		if err != nil {
			return nil, err
		}
		deploymentID, gatewayID := strings.TrimSpace(in.DeploymentID), strings.TrimSpace(in.GatewayID)
		if deploymentID == "" || gatewayID == "" {
			return nil, errors.New("deployment_id and gateway_id are required. Call get_llm_provider_deployments to see the provider's deployments")
		}
		d, err := t.LLMProviders.RestoreLLMProviderDeployment(ctx, modkit.OrgID(ctx), providerID, deploymentID, gatewayID)
		if err != nil {
			return nil, wrapToolError(toolName, err)
		}
		if d == nil {
			return nil, fmt.Errorf("%s: deployment service returned an empty response", toolName)
		}
		return toDeploymentItem(d), nil
	}
}

func listLLMProviderConsumers(t *Tools) func(context.Context, providerRefInput) (any, error) {
	return func(ctx context.Context, in providerRefInput) (any, error) {
		providerID, err := requireProviderID(in.ProviderID)
		if err != nil {
			return nil, err
		}
		consumers, err := t.LLMProviders.ListLLMProviderConsumers(ctx, modkit.OrgID(ctx), providerID)
		if err != nil {
			return nil, wrapToolError("list_llm_provider_consumers", err)
		}
		out := consumersOutput{ProviderID: providerID, Consumers: make([]consumerItem, 0, len(consumers))}
		for _, c := range consumers {
			out.Consumers = append(out.Consumers, consumerItem{
				ProxyID: c.ProxyID, ProxyName: c.ProxyName, ProjectName: c.ProjectName, ConsumerType: c.ConsumerType, ConsumerName: c.ConsumerName,
			})
		}
		out.Count = len(out.Consumers)
		return out, nil
	}
}

func optional(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

func toDeploymentsOutput(deployments []*gwmodels.Deployment) deploymentsOutput {
	out := deploymentsOutput{Deployments: make([]deploymentItem, 0, len(deployments))}
	for _, d := range deployments {
		if d != nil {
			out.Deployments = append(out.Deployments, toDeploymentItem(d))
		}
	}
	out.Count = len(out.Deployments)
	return out
}

func toDeploymentItem(d *gwmodels.Deployment) deploymentItem {
	status := d.UserStatus()
	item := deploymentItem{
		DeploymentID: d.DeploymentID.String(), GatewayID: d.GatewayUUID.String(),
		Status: string(status.Status), StatusReason: status.Reason, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
	}
	if d.BaseDeploymentID != nil {
		item.BaseDeploymentID = d.BaseDeploymentID.String()
	}
	return item
}
