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
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/agentcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// AgentCatalog provides agent.catalog/v1: it describes an A2A agent as the
// gateway serves it, for modules that list it elsewhere (an API portal). Only
// an agent with an A2A proxy is served by the gateway, and only the card the
// card worker fetched through the gateway carries the gateway's URLs, so a
// listing built from it never advertises the agent's own address.
type AgentCatalog struct {
	core     modkit.CoreAPI
	gateways gwrepo.GatewayRepository
	proxies  gwrepo.A2AProxyRepository
	cards    gwrepo.A2AAgentCardRepository
}

// NewAgentCatalog creates the catalog.
func NewAgentCatalog(
	core modkit.CoreAPI, gateways gwrepo.GatewayRepository, proxies gwrepo.A2AProxyRepository, cards gwrepo.A2AAgentCardRepository,
) *AgentCatalog {
	return &AgentCatalog{core: core, gateways: gateways, proxies: proxies, cards: cards}
}

var _ agentcatalogv1.Catalog = (*AgentCatalog)(nil)

// Describe returns the project's A2A agent in the organization's default
// environment (Lite routes agents there only). An agent with an A2A proxy is
// described as the gateway serves it; one without, from the card fetched from
// its registered card URL (Direct). An agent with neither comes back with
// agentcatalogv1.ErrNotExposed; one whose card is not fetched yet with
// agentcatalogv1.ErrCardNotReady.
func (c *AgentCatalog) Describe(ctx context.Context, orgID, projectName, agentName string) (*agentcatalogv1.Agent, error) {
	projectName, agentName = strings.TrimSpace(projectName), strings.TrimSpace(agentName)
	if projectName == "" || agentName == "" {
		return nil, agentcatalogv1.ErrNotFound
	}
	agent, err := LookupAgent(ctx, c.core, orgID, projectName, agentName)
	if err != nil {
		if errors.Is(err, gwerr.ErrAgentNotFound) || errors.Is(err, gwerr.ErrProjectNotFound) {
			return nil, agentcatalogv1.ErrNotFound
		}
		return nil, fmt.Errorf("failed to get the agent: %w", err)
	}
	if !a2aCapable(agent) {
		return nil, agentcatalogv1.ErrNotA2A
	}
	out := &agentcatalogv1.Agent{
		ID:          agent.ID,
		ProjectName: agent.ProjectName,
		Name:        agent.Name,
		DisplayName: agent.DisplayName,
	}
	if out.ProjectName == "" {
		out.ProjectName = projectName
	}
	env, err := LookupEnvironment(ctx, c.core, orgID, gwmodels.DefaultEnvironmentName)
	if errors.Is(err, gwerr.ErrEnvironmentNotFound) {
		// Without the default environment the gateway serves the agent nowhere.
		return out, agentcatalogv1.ErrNotExposed
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the default environment: %w", err)
	}
	envUUID, err := uuid.Parse(env.ID)
	if err != nil {
		return nil, fmt.Errorf("the default environment has an unexpected id %q: %w", env.ID, err)
	}
	if _, err := c.proxies.GetByEnvUUID(ctx, orgID, projectName, agentName, envUUID); err != nil {
		if errors.Is(err, gwrepo.ErrA2AProxyNotFound) {
			return c.describeDirect(ctx, out, orgID, projectName, agentName, env.Name, envUUID)
		}
		return nil, fmt.Errorf("failed to read the A2A proxy: %w", err)
	}
	gateway, err := c.ingressGateway(ctx, orgID, envUUID)
	if err != nil {
		return nil, err
	}
	if gateway == nil || strings.TrimSpace(gateway.Vhost) == "" {
		return out, agentcatalogv1.ErrNotExposed
	}
	out.URL = agentGatewayURL(gateway, agentName)
	out.CardURL = out.URL + a2aAgentCardPath
	card, err := c.cards.Get(ctx, orgID, projectName, agentName, env.Name)
	if err != nil {
		if errors.Is(err, gwrepo.ErrA2AAgentCardNotFound) {
			return out, agentcatalogv1.ErrCardNotReady
		}
		return nil, fmt.Errorf("failed to read the agent card: %w", err)
	}
	if len(card.Card) == 0 || !cardServedBy(card.Card, out.URL) {
		// Not fetched yet, or still the copy fetched from the agent before the
		// proxy was added: the worker replaces it with the gateway's, unless its
		// attempts ran out.
		return out, cardPending(card)
	}
	out.Card, out.CardHash = card.Card, card.CardHash
	return out, nil
}

// describeDirect describes an agent the gateway does not serve from the card the
// card worker fetched from its registered card URL: the agent's own card, URL
// and card URL. Without a registered URL it is ErrNotExposed; until a card of
// the agent's own is stored, ErrCardNotReady.
func (c *AgentCatalog) describeDirect(
	ctx context.Context, out *agentcatalogv1.Agent, orgID, projectName, agentName, envName string, envUUID uuid.UUID,
) (*agentcatalogv1.Agent, error) {
	card, err := c.cards.Get(ctx, orgID, projectName, agentName, envName)
	if err != nil {
		if errors.Is(err, gwrepo.ErrA2AAgentCardNotFound) {
			return out, agentcatalogv1.ErrNotExposed
		}
		return nil, fmt.Errorf("failed to read the agent card: %w", err)
	}
	if card.Source != gwmodels.A2AAgentCardSourceExternal || strings.TrimSpace(card.SourceURL) == "" {
		return out, agentcatalogv1.ErrNotExposed
	}
	out.Direct = true
	out.CardURL = card.SourceURL
	if len(card.Card) == 0 {
		return out, cardPending(card)
	}
	// Still the gateway's copy, kept from before the proxy was removed: the
	// worker replaces it with the agent's own.
	gateway, err := c.ingressGateway(ctx, orgID, envUUID)
	if err != nil {
		return nil, err
	}
	if gateway != nil && strings.TrimSpace(gateway.Vhost) != "" && cardServedBy(card.Card, agentGatewayURL(gateway, agentName)) {
		return out, cardPending(card)
	}
	out.URL = cardEndpoint(card.Card)
	out.Card, out.CardHash = card.Card, card.CardHash
	return out, nil
}

// cardEndpoint is the first A2A endpoint a card lists: its first supported
// interface (A2A 1.0), else its url (A2A 0.x); empty when it lists none.
func cardEndpoint(card json.RawMessage) string {
	var doc struct {
		URL                 string `json:"url"`
		SupportedInterfaces []struct {
			URL string `json:"url"`
		} `json:"supportedInterfaces"`
	}
	if err := json.Unmarshal(card, &doc); err != nil {
		return ""
	}
	for _, iface := range doc.SupportedInterfaces {
		if u := strings.TrimSpace(iface.URL); u != "" {
			return u
		}
	}
	return strings.TrimSpace(doc.URL)
}

// cardServedBy reports whether every interface the card lists is on the
// gateway's host and under the agent's gateway path, which is how the gateway
// rewrites the card it serves.
func cardServedBy(card json.RawMessage, gatewayURL string) bool {
	gw, err := url.Parse(gatewayURL)
	if err != nil || gw.Host == "" {
		return false
	}
	var doc struct {
		SupportedInterfaces []struct {
			URL string `json:"url"`
		} `json:"supportedInterfaces"`
	}
	if err := json.Unmarshal(card, &doc); err != nil || len(doc.SupportedInterfaces) == 0 {
		return false
	}
	// The gateway serves the agent under its own path on the ingress host, so a direct agent on
	// the same host but another path is not the gateway's copy.
	prefix := strings.TrimRight(gw.Path, "/")
	for _, iface := range doc.SupportedInterfaces {
		u, err := url.Parse(iface.URL)
		if err != nil || !strings.EqualFold(u.Host, gw.Host) {
			return false
		}
		if p := strings.TrimRight(u.Path, "/"); p != prefix && !strings.HasPrefix(p, prefix+"/") {
			return false
		}
	}
	return true
}

// cardPending is why a stored card can't be listed yet: the worker is still fetching it, or its
// attempts ran out (ErrCardFailed), which waiting won't fix.
func cardPending(card *gwmodels.A2AAgentCard) error {
	if card.Status == gwmodels.A2AAgentCardStatusFailed {
		return agentcatalogv1.ErrCardFailed
	}
	return agentcatalogv1.ErrCardNotReady
}

// ingressGateway is findIngressGateway with the request's context, so a cancelled request stops
// the query: the environment's first ingress gateway, or nil when none is mapped yet.
func (c *AgentCatalog) ingressGateway(ctx context.Context, orgID string, envUUID uuid.UUID) (*gwmodels.Gateway, error) {
	envID := envUUID.String()
	gateways, err := c.gateways.ListWithFiltersCtx(ctx, gwrepo.GatewayFilterOptions{
		OrganizationID:      orgID,
		FunctionalityTypeIn: gwmodels.IngressGatewayRoles,
		EnvironmentID:       &envID,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list gateways for environment %s: %w", envID, err)
	}
	for _, gw := range gateways {
		if gw != nil {
			return gw, nil
		}
	}
	return nil, nil //nolint:nilnil // No ingress gateway is mapped yet; the callers treat it as not exposed.
}
