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

package aigateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	// "github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modkit/contracts/subplanv1"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
)

// The module's tables reference core rows by id, without foreign keys. Its
// delete hooks run whether the module is on or off: the agent's records the
// teardown that revokes and undeploys it, the project's refuses to delete what
// the module still uses, the environment's and the LLM provider template's
// remove the module's rows of them, the LLM provider's refuse while LLM
// proxies or budgets use it and otherwise record the teardown that drops it
// from its gateways, the MCP server's refuse while agents use its proxy (the
// mcp_server.deleted handler then deletes the proxy), and
// the notification channel's refuse while budgets send warnings to it.
func (module) DeleteHooks(h modkit.Hooks) {
	h.OnDelete(modkit.ResourceAgent, modkit.Finalize, func(_ context.Context, req modkit.HookRequest) error {
		return gwsvc.RecordAgentTeardown(req.Tx, req)
	})
	h.OnDelete(modkit.ResourceProject, modkit.Finalize, finalizeProject)
	h.OnDelete(modkit.ResourceEnvironment, modkit.Finalize, finalizeEnvironment(h.Secrets()))
	imports := gwrepo.NewGatewayImportRepo(h.DB())
	h.OnDelete(modkit.ResourceLLMProviderTemplate, modkit.Finalize, func(ctx context.Context, req modkit.HookRequest) error {
		handle, _ := req.Object["handle"].(string)
		if err := gwrepo.DeleteLLMProviderTemplateConfig(req.Tx, req.OrgID, handle); err != nil {
			return err
		}
		return imports.ForgetTemplate(ctx, req.Tx, req.OrgID, handle)
	})
	h.OnDelete(modkit.ResourceLLMProvider, modkit.Validate, func(ctx context.Context, req modkit.HookRequest) error {
		db := h.DB().WithContext(ctx)
		if err := refuseProviderInUse(db, req); err != nil {
			return err
		}
		return refuseProviderUsedByBudgets(ctx, db, req)
	})
	h.OnDelete(modkit.ResourceLLMProvider, modkit.Finalize, func(ctx context.Context, req modkit.HookRequest) error {
		// Checked again in the delete's transaction: a proxy or budget may have been created since Validate.
		if err := refuseProviderInUse(req.Tx, req); err != nil {
			return err
		}
		if err := refuseProviderUsedByBudgets(ctx, req.Tx, req); err != nil {
			return err
		}
		// Read before the claim is forgotten: an imported provider is never deleted from the gateway that holds it.
		claim, err := imports.ClaimOfCore(ctx, req.Tx, req.OrgID, gwmodels.CoreKindProvider, req.ID)
		if err != nil {
			return fmt.Errorf("read the import claim of LLM provider %s: %w", req.ID, err)
		}
		if err := imports.ForgetCore(ctx, req.Tx, req.OrgID, gwmodels.CoreKindProvider, req.ID); err != nil {
			return fmt.Errorf("forget the imports of LLM provider %s: %w", req.ID, err)
		}
		if claim != nil {
			return gwsvc.RecordImportedLLMProviderTeardown(ctx, req.Tx, req.OrgID, req.ID)
		}
		return gwsvc.RecordLLMProviderTeardown(ctx, req.Tx, req.OrgID, req.ID)
	})
	// A Model's or model endpoint's gateway config and artifact go with it; the deleted handlers drop it from the
	// gateways recorded here.
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// // Neither goes while agent model configurations bind it: checked again in the delete's transaction.
	// h.OnDelete(modkit.ResourceModel, modkit.Validate, func(ctx context.Context, req modkit.HookRequest) error {
	// 	return refuseModelBound(ctx, h.DB(), req)
	// })
	h.OnDelete(modkit.ResourceModel, modkit.Finalize, func(ctx context.Context, req modkit.HookRequest) error {
		// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
		// if err := refuseModelBound(ctx, req.Tx, req); err != nil {
		// 	return err
		// }
		if err := imports.ForgetCore(ctx, req.Tx, req.OrgID, gwmodels.CoreKindModel, req.ID); err != nil {
			return fmt.Errorf("forget the imports of Model %s: %w", req.ID, err)
		}
		return gwsvc.RecordModelTeardown(ctx, req.Tx, req.OrgID, req.ID, gwmodels.KindModel)
	})
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// h.OnDelete(modkit.ResourceModelEndpoint, modkit.Validate, func(ctx context.Context, req modkit.HookRequest) error {
	// 	return refuseEndpointBound(ctx, h.DB(), req)
	// })
	h.OnDelete(modkit.ResourceModelEndpoint, modkit.Finalize, func(ctx context.Context, req modkit.HookRequest) error {
		// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
		// if err := refuseEndpointBound(ctx, req.Tx, req); err != nil {
		// 	return err
		// }
		// A deleted import's handle goes back to the gateways, which may push it again. Its gateways are left out of
		// the teardown, as each runs its own.
		if err := imports.ForgetCore(ctx, req.Tx, req.OrgID, gwmodels.CoreKindModelEndpoint, req.ID); err != nil {
			return fmt.Errorf("forget the imports of model endpoint %s: %w", req.ID, err)
		}
		return gwsvc.RecordModelTeardown(ctx, req.Tx, req.OrgID, req.ID, gwmodels.KindModelEndpoint)
	})
	h.OnDelete(modkit.ResourceMCPServer, modkit.Validate, func(ctx context.Context, req modkit.HookRequest) error {
		return refuseServerProxyInUse(h.DB().WithContext(ctx), req)
	})
	h.OnDelete(modkit.ResourceEventDestination, modkit.Validate, channelInUse(h.DB))
	// Checked again in the delete's transaction: an agent may have taken up the proxy since Validate. The proxy
	// itself is deleted by the mcp_server.deleted handler, which the delete's event starts; that handler also
	// forgets a gateway's claim on the server, which tells it which gateways to send the proxy's delete to.
	h.OnDelete(modkit.ResourceMCPServer, modkit.Finalize, func(_ context.Context, req modkit.HookRequest) error {
		return refuseServerProxyInUse(req.Tx, req)
	})
}

// providerProxiesNamed bounds the proxies a refused provider or MCP server delete names.
const providerProxiesNamed = 10

// refuseProviderInUse refuses, with 409, to delete an LLM provider that LLM
// proxies front, naming them.
func refuseProviderInUse(db *gorm.DB, req modkit.HookRequest) error {
	handles, total, err := gwrepo.LLMProxiesUsing(db, req.OrgID, req.ID, providerProxiesNamed)
	if err != nil {
		return fmt.Errorf("list the LLM proxies of LLM provider %s: %w", req.ID, err)
	}
	if total == 0 {
		return nil
	}
	named := strings.Join(handles, ", ")
	if more := total - int64(len(handles)); more > 0 {
		named += fmt.Sprintf(" and %d more", more)
	}
	handle, _ := req.Object["handle"].(string)
	proxies := "LLM proxies"
	if total == 1 {
		proxies = "LLM proxy"
	}
	// Most of these proxies are an agent's model configuration, which is what the user removes.
	return &modkit.Error{
		Status: http.StatusConflict,
		Message: fmt.Sprintf("LLM provider %q is in use by %d %s (%s). Remove the agent model configurations "+
			"or LLM proxies that use it first.", handle, total, proxies, named),
	}
}

// refuseProviderUsedByBudgets refuses, with 409, to delete an LLM provider that budgets
// filter on, naming them. Budgets name the provider by its handle.
func refuseProviderUsedByBudgets(ctx context.Context, db *gorm.DB, req modkit.HookRequest) error {
	handle, _ := req.Object["handle"].(string)
	// A budget names a provider in a filter or in an exemption.
	budgets, err := gwrepo.BudgetsUsing(db.WithContext(ctx), req.OrgID, func(b gwmodels.Budget) bool {
		// A gateway's budget names that gateway's providers, which the gateway checks itself.
		if b.Origin == gwmodels.BudgetOriginGateway {
			return false
		}
		c := b.Configuration
		names := func(typ string, id *string) bool {
			return typ == gwmodels.BudgetFilterLLMProvider && id != nil && *id == handle
		}
		return slices.ContainsFunc(c.Filters, func(f gwmodels.BudgetFilter) bool { return names(f.Type, f.ID) }) ||
			slices.ContainsFunc(c.Exemptions, func(e gwmodels.BudgetExemption) bool { return names(e.Type, e.ID) })
	})
	if err != nil {
		return fmt.Errorf("list the budgets of LLM provider %s: %w", req.ID, err)
	}
	if len(budgets) == 0 {
		return nil
	}
	return &modkit.Error{
		Status:  http.StatusConflict,
		Message: fmt.Sprintf("LLM provider %q is used by budget(s) %s; change or delete them first", handle, strings.Join(budgets, ", ")),
	}
}

// refuseServerProxyInUse refuses, with 409, to delete an MCP server while agents use its proxy: the delete takes the
// proxy with it, and an agent's MCP connection cannot lose its proxy.
func refuseServerProxyInUse(db *gorm.DB, req modkit.HookRequest) error {
	proxies, total, err := gwrepo.MCPProxiesFronting(db, req.OrgID, req.ID, providerProxiesNamed)
	if err != nil {
		return fmt.Errorf("list the MCP proxies of MCP server %s: %w", req.ID, err)
	}
	if total == 0 {
		return nil
	}
	var used int64
	err = db.Raw(`SELECT COUNT(*) FROM mod_ai_gateway_agent_model_config_mcp c
		JOIN mod_ai_gateway_mcp_proxies p ON p.id = c.mcp_proxy_id
		WHERE p.org_id = ? AND p.mcp_server_id = ?`, req.OrgID, req.ID).Scan(&used).Error
	if err != nil {
		return fmt.Errorf("count the agents using the proxy of MCP server %s: %w", req.ID, err)
	}
	if used == 0 {
		return nil
	}
	handle, _ := req.Object["handle"].(string)
	return &modkit.Error{
		Status: http.StatusConflict,
		Message: fmt.Sprintf("MCP server %q has a proxy (%s) that %d agent MCP connection(s) use; remove them first",
			handle, strings.Join(proxies, ", "), used),
	}
}

// proxyRedeployer redeploys the MCP proxies fronting an MCP server.
type proxyRedeployer interface {
	RedeployProxiesOn(ctx context.Context, orgID, serverID string) error
	// DeleteServerProxies deletes the proxies of a deleted MCP server.
	DeleteServerProxies(ctx context.Context, orgID, serverID string) error
}

// providerDeployer redeploys an LLM provider and drops a deleted one from its gateways.
type providerDeployer interface {
	RedeployLLMProvider(ctx context.Context, orgID, providerID string) error
	TeardownLLMProvider(ctx context.Context, providerID string) error
}

// fromThisModule reports whether the event is about a row this module manages. The module pushes those rows
// itself, so it has nothing to redeploy.
func fromThisModule(e modkit.Event) bool {
	var d struct {
		Managed struct {
			Manager string `json:"manager"`
		} `json:"managed"`
	}
	if err := json.Unmarshal(e.Data, &d); err != nil {
		return false
	}
	return d.Managed.Manager == Name
}

// agentProxyRedeployer re-renders the MCP proxies an agent is connected to.
type agentProxyRedeployer interface {
	RedeployAgentMCPProxies(ctx context.Context, orgID, agentID string) error
}

// subscribeAgentIdentity redeploys an agent's MCP proxies when its identity changes: the renderer decides from the
// connected agents' identities whether a proxy's external issuers can be served.
func subscribeAgentIdentity(rt modkit.Runtime, proxies agentProxyRedeployer) {
	rt.Subscribe(modkit.EventAgentUpdated, func(ctx context.Context, e modkit.Event) error {
		var d struct {
			ID              string `json:"id"`
			IdentityChanged bool   `json:"identityChanged"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return fmt.Errorf("read the agent update event: %w", err)
		}
		if !d.IdentityChanged {
			return nil
		}
		return proxies.RedeployAgentMCPProxies(ctx, e.OrgID, d.ID)
	})
}

// subscribeMCPServers has the mcp_server.updated handler redeploy every MCP
// proxy that fronts the server wherever it is placed, so the gateways pull its
// new upstream, and the mcp_server.deleted handler delete the server's proxy,
// which goes with it. A failed delete is retried with the event.
func subscribeMCPServers(rt modkit.Runtime, proxies proxyRedeployer, issuers gwrepo.MCPProxyIssuerRepository) {
	rt.Subscribe(modkit.EventMCPServerUpdated, mcpServerUpdated(rt, proxies, issuers))
	rt.Subscribe(modkit.EventMCPServerDeleted, func(ctx context.Context, e modkit.Event) error {
		var d struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return err
		}
		return proxies.DeleteServerProxies(ctx, e.OrgID, d.ID)
	})
}

func mcpServerUpdated(rt modkit.Runtime, proxies proxyRedeployer, issuers gwrepo.MCPProxyIssuerRepository) func(context.Context, modkit.Event) error {
	return func(ctx context.Context, e modkit.Event) error {
		if fromThisModule(e) {
			return nil
		}
		var d struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return err
		}
		// The redeploy runs whatever the cleanup does; both errors go back so the dispatcher retries.
		cleanupErr := pruneRulesOfRemovedTools(ctx, rt, issuers, e.OrgID, d.ID)
		redeployErr := proxies.RedeployProxiesOn(ctx, e.OrgID, d.ID)
		return errors.Join(redeployErr, cleanupErr)
	}
}

// pruneSkewMargin is how far before the prune started a rule must have been saved to be pruned. A rule saved within
// it (the same microsecond, or on a replica whose clock runs behind) is left for the next prune: a leftover rule for a
// removed tool restricts nothing.
const pruneSkewMargin = 5 * time.Second

// pruneCutoff is the time before which rules may be pruned, given when the prune started.
func pruneCutoff(start time.Time) time.Time { return start.Add(-pruneSkewMargin) }

// pruneRulesOfRemovedTools deletes the issuer tool rules for tools the MCP server no longer lists. A server that
// lists no tools is left alone, as validation treats that as "tools unknown", and so is one whose tool list cannot be
// parsed (logged; a retry would not help). A failed read or delete is returned. A rule saved within pruneSkewMargin of the
// tool list being read, or after, is kept: it may have been validated against a newer list.
func pruneRulesOfRemovedTools(ctx context.Context, rt modkit.Runtime, issuers gwrepo.MCPProxyIssuerRepository, orgID, serverID string) error {
	cutoff := pruneCutoff(dbx.Now()) // the clock the rule writers stamp updated_at with, taken before the tool list is read
	server, err := rt.Core().GetMCPServerByID(ctx, orgID, serverID)
	if err != nil {
		return fmt.Errorf("read the tools of MCP server %s: %w", serverID, err)
	}
	names, err := gwsvc.MCPServerToolNames(server)
	if err != nil {
		rt.Logger().Warn("MCP server updated: reading its tool list failed; tool rules not pruned", "orgId", orgID, "serverId", serverID, "error", err)
		return nil
	}
	if len(names) == 0 {
		return nil
	}
	pruned, err := issuers.PruneRulesForServer(ctx, orgID, serverID, names, cutoff)
	if err != nil {
		return fmt.Errorf("prune the tool rules of MCP server %s: %w", serverID, err)
	}
	if pruned > 0 {
		rt.Logger().Info("MCP server updated: pruned tool rules of removed tools", "orgId", orgID, "serverId", serverID, "prunedRuleCount", pruned)
	}
	return nil
}

// subscribeLLMProviders has the llm_provider.updated handler redeploy a
// provider wherever it is placed, so the gateways pull its new upstream, and
// the llm_provider.deleted handler drop a deleted provider from the gateways
// its finalize hook recorded.
func subscribeLLMProviders(rt modkit.Runtime, deployments providerDeployer, models *gwsvc.ModelGatewayService) {
	providerID := func(e modkit.Event) (string, error) {
		var d struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return "", err
		}
		return d.ID, nil
	}
	rt.Subscribe(modkit.EventLLMProviderUpdated, func(ctx context.Context, e modkit.Event) error {
		id, err := providerID(e)
		if err != nil {
			return err
		}
		// The Models that target the provider render its upstream too, including a provider a gateway created.
		if models != nil {
			if err := models.RedeployModelsOf(ctx, e.OrgID, id); err != nil {
				return err
			}
		}
		if fromThisModule(e) {
			return nil
		}
		return deployments.RedeployLLMProvider(ctx, e.OrgID, id)
	})
	rt.Subscribe(modkit.EventLLMProviderDeleted, func(ctx context.Context, e modkit.Event) error {
		id, err := providerID(e)
		if err != nil {
			return err
		}
		return deployments.TeardownLLMProvider(ctx, id)
	})
}

// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
// // refuseModelBound refuses, with 409, to delete a Model that agent model configurations bind, naming them.
// func refuseModelBound(ctx context.Context, db *gorm.DB, req modkit.HookRequest) error {
// 	id, err := uuid.Parse(req.ID)
// 	if err != nil {
// 		return fmt.Errorf("invalid Model id %q: %w", req.ID, err)
// 	}
// 	names, err := gwsvc.ModelUsers(db)(ctx, req.OrgID, id)
// 	if err != nil || len(names) == 0 {
// 		return err
// 	}
// 	handle, _ := req.Object["handle"].(string)
// 	return &modkit.Error{
// 		Status:  http.StatusConflict,
// 		Message: fmt.Sprintf("Model %q is used by agent model configuration(s) %s; delete them first", handle, strings.Join(names, ", ")),
// 	}
// }
//
// // refuseEndpointBound refuses, with 409, to delete a model endpoint that agent model configurations call.
// func refuseEndpointBound(ctx context.Context, db *gorm.DB, req modkit.HookRequest) error {
// 	handle, _ := req.Object["handle"].(string)
// 	names, err := gwsvc.EndpointUsers(db)(ctx, req.OrgID, handle)
// 	if err != nil || len(names) == 0 {
// 		return err
// 	}
// 	return &modkit.Error{
// 		Status:  http.StatusConflict,
// 		Message: fmt.Sprintf("model endpoint %q is used by agent model configuration(s) %s; delete them first", handle, strings.Join(names, ", ")),
// 	}
// }

// subscribeModels has the model.updated and model_endpoint.updated handlers redeploy the artifact wherever it is
// placed, and the deleted handlers drop it from the gateways its finalize hook recorded; a deleted Model's provider
// keys are revoked too.
func subscribeModels(rt modkit.Runtime, models *gwsvc.ModelGatewayService) {
	id := func(e modkit.Event) (string, error) {
		var d struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return "", err
		}
		return d.ID, nil
	}
	rt.Subscribe(modkit.EventModelUpdated, func(ctx context.Context, e modkit.Event) error {
		// A Model a gateway pushed is that gateway's to serve.
		if fromThisModule(e) {
			return nil
		}
		modelID, err := id(e)
		if err != nil {
			return err
		}
		return models.RedeployModel(ctx, e.OrgID, modelID)
	})
	rt.Subscribe(modkit.EventModelDeleted, func(ctx context.Context, e modkit.Event) error {
		var m modkit.Model
		if err := json.Unmarshal(e.Data, &m); err != nil {
			return err
		}
		if err := models.Teardown(ctx, m.ID); err != nil {
			return err
		}
		if err := models.SettleModelsOnlyProvidersOf(ctx, e.OrgID, m); err != nil {
			return err
		}
		return models.RevokeModelKeys(ctx, e.OrgID, m)
	})
	rt.Subscribe(modkit.EventModelEndpointUpdated, func(ctx context.Context, e modkit.Event) error {
		// An endpoint a gateway pushed is that gateway's to serve: the module wrote it, and sends it nowhere.
		if fromThisModule(e) {
			return nil
		}
		endpointID, err := id(e)
		if err != nil {
			return err
		}
		return models.RedeployModelEndpoint(ctx, e.OrgID, endpointID)
	})
	rt.Subscribe(modkit.EventModelEndpointDeleted, func(ctx context.Context, e modkit.Event) error {
		endpointID, err := id(e)
		if err != nil {
			return err
		}
		return models.Teardown(ctx, endpointID)
	})
}

// subscribePlanDeletions has the subscription_plan.deleted handler tell the organization's gateways to drop the
// plan. A plan is deleted only while nothing uses it, but a gateway may still hold it from subscriptions that have
// since ended.
func subscribePlanDeletions(rt modkit.Runtime, planGateways gwsvc.PlanGateways) {
	rt.Subscribe(modkit.EventSubscriptionPlanDeleted, planDeleted(planGateways))
}

func planDeleted(planGateways gwsvc.PlanGateways) func(context.Context, modkit.Event) error {
	return func(ctx context.Context, e modkit.Event) error {
		var p modkit.SubscriptionPlan
		if err := json.Unmarshal(e.Data, &p); err != nil {
			return fmt.Errorf("decode deleted subscription plan event: %w", err)
		}
		if err := planGateways.PlanChanged(ctx, e.OrgID, subplanv1.Deleted,
			subplanv1.Plan{ID: p.ID, Handle: p.Handle, Name: p.DisplayName}); err != nil {
			return fmt.Errorf("tell gateways subscription plan %s was deleted: %w", p.ID, err)
		}
		return nil
	}
}

// subscribeLLMProviderTemplates has the llm_provider_template handlers tell the organization's gateways that one of
// its templates was created, changed or deleted: a gateway fetches a created or changed one (and re-applies the
// providers built from it), and drops a deleted one that nothing it serves uses. A failed send is retried with the
// event, and a gateway that gets an event twice changes nothing the second time.
func subscribeLLMProviderTemplates(rt modkit.Runtime, notifier templateNotifier) {
	gatewayEvents := map[string]string{
		modkit.EventLLMProviderTemplateCreated: gwsvc.LLMProviderTemplateCreatedEvent,
		modkit.EventLLMProviderTemplateUpdated: gwsvc.LLMProviderTemplateUpdatedEvent,
		modkit.EventLLMProviderTemplateDeleted: gwsvc.LLMProviderTemplateDeletedEvent,
	}
	for coreEvent, gatewayEvent := range gatewayEvents {
		rt.Subscribe(coreEvent, func(ctx context.Context, e modkit.Event) error {
			var d struct {
				Handle string `json:"handle"`
			}
			if err := json.Unmarshal(e.Data, &d); err != nil {
				return err
			}
			if d.Handle == "" {
				return fmt.Errorf("%s event %s names no template", e.Type, e.ID)
			}
			return notifier.Notify(ctx, e.OrgID, gatewayEvent, d.Handle)
		})
	}
}

// templateNotifier is what the template handlers send through (gwsvc.LLMProviderTemplateNotifier).
type templateNotifier interface {
	Notify(ctx context.Context, ouID, eventType, handle string) error
}

// subscribeAgentTeardown has the agent.deleted handler revoke and undeploy
// what a deleted agent held (see gwsvc/agent_bindings.go).
func subscribeAgentTeardown(rt modkit.Runtime, agents *gwsvc.AgentGatewayService) {
	rt.Subscribe(modkit.EventAgentDeleted, func(ctx context.Context, e modkit.Event) error {
		var d struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return err
		}
		return agents.TeardownAgent(ctx, d.ID)
	})
}

// projectTables hold rows that belong to a project.
var projectTables = []struct{ table, what string }{
	{"mod_ai_gateway_llm_proxies", "LLM proxy(ies)"},
	{"mod_ai_gateway_mcp_proxies", "MCP proxy(ies)"},
}

// channelInUse refuses to delete a notification channel that budgets send warnings to
// by handle.
func channelInUse(db func() *gorm.DB) modkit.HookFunc {
	return func(ctx context.Context, req modkit.HookRequest) error {
		handle, _ := req.Object["handle"].(string)
		budgets, err := gwrepo.ChannelBudgets(db().WithContext(ctx), req.OrgID, handle)
		if err != nil || len(budgets) == 0 {
			return err
		}
		return &modkit.Error{
			Status:  http.StatusConflict,
			Message: fmt.Sprintf("budget(s) %s send warnings to it; remove it from them first", strings.Join(budgets, ", ")),
		}
	}
}

func finalizeProject(_ context.Context, req modkit.HookRequest) error {
	var left []string
	for _, t := range projectTables {
		var n int64
		if err := req.Tx.Raw("SELECT COUNT(*) FROM "+t.table+" WHERE org_id = ? AND project_id = ?", req.OrgID, req.ID).Scan(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			left = append(left, fmt.Sprintf("%d %s", n, t.what))
		}
	}
	if len(left) == 0 {
		return nil
	}
	name, _ := req.Object["name"].(string)
	return &modkit.Error{
		Status:  http.StatusConflict,
		Message: fmt.Sprintf("project %q still has %s; delete them first", name, strings.Join(left, ", ")),
	}
}

// environmentTables hold rows of one environment, removed with it.
var environmentTables = []string{
	"mod_ai_gateway_environment_default_gateways",
	"mod_ai_gateway_gateway_environments",
	"mod_ai_gateway_mcp_proxy_endpoint_environments",
	"mod_ai_gateway_agent_model_config_llm",
	// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
	// "mod_ai_gateway_agent_model_config_model",
	"mod_ai_gateway_agent_model_config_mcp_envs",
	"mod_ai_gateway_agent_model_config_vars",
	"mod_ai_gateway_agent_gateway_settings",
	"mod_ai_gateway_ai_applications",
	"mod_ai_gateway_agent_exposures",
	"mod_ai_gateway_agent_cards",
	"mod_ai_gateway_a2a_proxies",
}

// finalizeEnvironment refuses while a gateway mapped to the environment
// serves artifacts, and otherwise removes the module's rows of it and the
// credentials they own.
func finalizeEnvironment(secrets modkit.Secrets) modkit.HookFunc {
	return func(ctx context.Context, req modkit.HookRequest) error {
		return finalizeEnvironmentRows(ctx, secrets, req)
	}
}

func finalizeEnvironmentRows(ctx context.Context, secrets modkit.Secrets, req modkit.HookRequest) error {
	var serving int64
	err := req.Tx.Raw(`SELECT COUNT(*) FROM mod_ai_gateway_artifact_gateway_status s
		JOIN mod_ai_gateway_gateway_environments ge ON ge.gateway_id = s.gateway_id
		WHERE ge.org_id = ? AND ge.environment_id = ?`, req.OrgID, req.ID).Scan(&serving).Error
	if err != nil {
		return err
	}
	if serving > 0 {
		name, _ := req.Object["name"].(string)
		return &modkit.Error{
			Status:  http.StatusConflict,
			Message: fmt.Sprintf("environment %q has gateways serving %d artifact(s); undeploy them or unmap the gateways first", name, serving),
		}
	}
	if err := gwrepo.DeleteA2AProxySecrets(ctx, req.Tx, secrets, "org_id = ? AND environment_id = ?", req.OrgID, req.ID); err != nil {
		return err
	}
	for _, table := range environmentTables {
		if err := req.Tx.Exec("DELETE FROM "+table+" WHERE org_id = ? AND environment_id = ?", req.OrgID, req.ID).Error; err != nil {
			return fmt.Errorf("delete %s of environment %s: %w", table, req.ID, err)
		}
	}
	return nil
}
