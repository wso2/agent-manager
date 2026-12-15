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
	"testing"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/agentcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

const (
	catalogTestOrg   = "org-1"
	catalogTestEnvID = "6f1c2c3e-5d4a-4e7b-9c10-2a6f3e9d1b77"
	catalogTestAgent = "8b1f2c3e-5d4a-4e7b-9c10-2a6f3e9d1b77"
)

const gatewayCard = `{"name":"Invoice Triage","version":"1.2.0",
	"supportedInterfaces":[{"url":"https://gw.example.com/triage","protocolBinding":"JSONRPC"}]}`

type agentCatalogFixture struct {
	agent    modkit.Agent
	agentErr error
	envErr   error
	proxyErr error
	gateway  *gwmodels.Gateway
	card     *gwmodels.A2AAgentCard
	cardErr  error
}

func (f agentCatalogFixture) catalog() *AgentCatalog {
	core := &gwtest.Core{
		GetAgentFunc: func(context.Context, string, string, string) (*modkit.Agent, error) {
			if f.agentErr != nil {
				return nil, f.agentErr
			}
			a := f.agent
			return &a, nil
		},
		GetProjectFunc: func(context.Context, string, string) (*modkit.Project, error) {
			return &modkit.Project{Name: "finance"}, nil
		},
		GetEnvironmentFunc: func(context.Context, string, string) (*modkit.Environment, error) {
			if f.envErr != nil {
				return nil, f.envErr
			}
			return &modkit.Environment{ID: catalogTestEnvID, Name: gwmodels.DefaultEnvironmentName}, nil
		},
	}
	gateways := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, opts gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			if opts.OrganizationID != catalogTestOrg || opts.EnvironmentID == nil || *opts.EnvironmentID != catalogTestEnvID {
				return []*gwmodels.Gateway{}, nil
			}
			if f.gateway == nil {
				return []*gwmodels.Gateway{}, nil
			}
			return []*gwmodels.Gateway{f.gateway}, nil
		},
	}
	proxies := &gwrepomocks.A2AProxyRepositoryMock{
		GetByEnvUUIDFunc: func(context.Context, string, string, string, uuid.UUID) (*gwmodels.A2AProxy, error) {
			if f.proxyErr != nil {
				return nil, f.proxyErr
			}
			return &gwmodels.A2AProxy{}, nil
		},
	}
	cards := &gwrepomocks.A2AAgentCardRepositoryMock{
		GetFunc: func(context.Context, string, string, string, string) (*gwmodels.A2AAgentCard, error) {
			if f.cardErr != nil {
				return nil, f.cardErr
			}
			return f.card, nil
		},
	}
	return NewAgentCatalog(core, gateways, proxies, cards)
}

func exposedAgentFixture() agentCatalogFixture {
	return agentCatalogFixture{
		agent:   modkit.Agent{ID: catalogTestAgent, Name: "triage", DisplayName: "Invoice Triage", Provisioning: "external"},
		gateway: &gwmodels.Gateway{Vhost: "https://gw.example.com"},
		card:    &gwmodels.A2AAgentCard{Card: json.RawMessage(gatewayCard), CardHash: "h1"},
	}
}

func TestAgentCatalogDescribe(t *testing.T) {
	ctx := context.Background()

	t.Run("an agent with an A2A proxy and its gateway card", func(t *testing.T) {
		got, err := exposedAgentFixture().catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
		if err != nil {
			t.Fatalf("Describe: %v", err)
		}
		if got.ID != catalogTestAgent || got.ProjectName != "finance" || got.Name != "triage" || got.DisplayName != "Invoice Triage" {
			t.Errorf("unexpected agent: %+v", got)
		}
		if got.URL != "https://gw.example.com/triage" {
			t.Errorf("URL = %q", got.URL)
		}
		if got.CardURL != "https://gw.example.com/triage/.well-known/agent-card.json" {
			t.Errorf("CardURL = %q", got.CardURL)
		}
		if string(got.Card) != gatewayCard || got.CardHash != "h1" {
			t.Errorf("card not returned as stored: %s %q", got.Card, got.CardHash)
		}
	})

	t.Run("an unknown agent", func(t *testing.T) {
		f := exposedAgentFixture()
		f.agentErr = modkit.ErrNotFound
		if _, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "nope"); !errors.Is(err, agentcatalogv1.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("a blank name", func(t *testing.T) {
		if _, err := exposedAgentFixture().catalog().Describe(ctx, catalogTestOrg, "finance", " "); !errors.Is(err, agentcatalogv1.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("an agent that does not serve A2A", func(t *testing.T) {
		f := exposedAgentFixture()
		f.agent.Provisioning = "internal"
		if _, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage"); !errors.Is(err, agentcatalogv1.ErrNotA2A) {
			t.Fatalf("err = %v, want ErrNotA2A", err)
		}
	})

	t.Run("an agent with neither an A2A proxy nor a card URL is not exposed", func(t *testing.T) {
		f := exposedAgentFixture()
		f.proxyErr = gwrepo.ErrA2AProxyNotFound
		f.cardErr = gwrepo.ErrA2AAgentCardNotFound
		got, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
		if !errors.Is(err, agentcatalogv1.ErrNotExposed) {
			t.Fatalf("err = %v, want ErrNotExposed", err)
		}
		if got == nil || got.ID != catalogTestAgent || got.URL != "" || got.Card != nil {
			t.Errorf("want the agent without URL or card, got %+v", got)
		}
	})

	t.Run("no default environment: served nowhere, so not exposed", func(t *testing.T) {
		f := exposedAgentFixture()
		f.envErr = modkit.ErrNotFound
		got, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
		if !errors.Is(err, agentcatalogv1.ErrNotExposed) {
			t.Fatalf("err = %v, want ErrNotExposed", err)
		}
		if got == nil || got.ID != catalogTestAgent || got.ProjectName != "finance" || got.URL != "" || got.CardURL != "" || got.Card != nil {
			t.Errorf("want the agent without URLs or card, got %+v", got)
		}
	})

	t.Run("the default environment can't be read", func(t *testing.T) {
		f := exposedAgentFixture()
		down := errors.New("core down")
		f.envErr = down
		got, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
		if !errors.Is(err, down) || errors.Is(err, agentcatalogv1.ErrNotExposed) || got != nil {
			t.Fatalf("got %+v, %v; want the error, not ErrNotExposed", got, err)
		}
	})

	t.Run("no ingress gateway", func(t *testing.T) {
		f := exposedAgentFixture()
		f.gateway = nil
		if _, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage"); !errors.Is(err, agentcatalogv1.ErrNotExposed) {
			t.Fatalf("err = %v, want ErrNotExposed", err)
		}
	})

	t.Run("card not fetched yet", func(t *testing.T) {
		f := exposedAgentFixture()
		f.cardErr = gwrepo.ErrA2AAgentCardNotFound
		got, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
		if !errors.Is(err, agentcatalogv1.ErrCardNotReady) {
			t.Fatalf("err = %v, want ErrCardNotReady", err)
		}
		if got == nil || got.URL == "" || got.Card != nil {
			t.Errorf("want the URLs without a card, got %+v", got)
		}
	})

	t.Run("card still the agent's own copy", func(t *testing.T) {
		f := exposedAgentFixture()
		f.card = &gwmodels.A2AAgentCard{Card: json.RawMessage(
			`{"supportedInterfaces":[{"url":"https://agent.internal/triage","protocolBinding":"JSONRPC"}]}`)}
		if _, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage"); !errors.Is(err, agentcatalogv1.ErrCardNotReady) {
			t.Fatalf("err = %v, want ErrCardNotReady", err)
		}
	})

	t.Run("card with one interface off the gateway", func(t *testing.T) {
		f := exposedAgentFixture()
		f.card = &gwmodels.A2AAgentCard{Card: json.RawMessage(`{"supportedInterfaces":[
			{"url":"https://gw.example.com/triage"},{"url":"https://agent.internal/triage"}]}`)}
		if _, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage"); !errors.Is(err, agentcatalogv1.ErrCardNotReady) {
			t.Fatalf("err = %v, want ErrCardNotReady", err)
		}
	})

	// Not routed through the gateway: described from the card fetched from the
	// agent's registered card URL, so it can still be listed (the gateway is
	// preferred, not required).
	directFixture := func(card string) agentCatalogFixture {
		f := exposedAgentFixture()
		f.proxyErr = gwrepo.ErrA2AProxyNotFound
		f.card = &gwmodels.A2AAgentCard{
			Source: gwmodels.A2AAgentCardSourceExternal, SourceURL: "https://agent.example.com/.well-known/agent-card.json",
			Card: json.RawMessage(card), CardHash: "h2",
		}
		return f
	}
	const ownCard = `{"name":"Invoice Triage","supportedInterfaces":[{"url":"https://agent.example.com/a2a","protocolBinding":"JSONRPC"}]}`

	t.Run("an agent without an A2A proxy, from its own card", func(t *testing.T) {
		got, err := directFixture(ownCard).catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
		if err != nil {
			t.Fatalf("Describe: %v", err)
		}
		if !got.Direct {
			t.Error("want Direct")
		}
		if got.URL != "https://agent.example.com/a2a" {
			t.Errorf("URL = %q, want the first interface of the agent's card", got.URL)
		}
		if got.CardURL != "https://agent.example.com/.well-known/agent-card.json" {
			t.Errorf("CardURL = %q, want the registered card URL", got.CardURL)
		}
		if string(got.Card) != ownCard || got.CardHash != "h2" {
			t.Errorf("card not returned as stored: %s %q", got.Card, got.CardHash)
		}
	})

	t.Run("an agent without an A2A proxy whose card is not fetched yet", func(t *testing.T) {
		got, err := directFixture("").catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
		if !errors.Is(err, agentcatalogv1.ErrCardNotReady) {
			t.Fatalf("err = %v, want ErrCardNotReady", err)
		}
		if got == nil || !got.Direct || got.CardURL == "" || got.Card != nil {
			t.Errorf("want the card URL without a card, got %+v", got)
		}
	})

	t.Run("an agent without an A2A proxy still holding the gateway's card", func(t *testing.T) {
		if _, err := directFixture(gatewayCard).catalog().Describe(ctx, catalogTestOrg, "finance", "triage"); !errors.Is(err, agentcatalogv1.ErrCardNotReady) {
			t.Fatalf("err = %v, want ErrCardNotReady", err)
		}
	})

	t.Run("an A2A 0.x card names its endpoint in url", func(t *testing.T) {
		got, err := directFixture(`{"name":"Invoice Triage","url":"https://agent.example.com/v0"}`).catalog().
			Describe(ctx, catalogTestOrg, "finance", "triage")
		if err != nil {
			t.Fatalf("Describe: %v", err)
		}
		if got.URL != "https://agent.example.com/v0" {
			t.Errorf("URL = %q", got.URL)
		}
	})
}

// A stored card whose fetch attempts ran out is ErrCardFailed, which waiting won't fix; one still
// being fetched stays ErrCardNotReady. A missing card row says nothing about a failure.
func TestAgentCatalogDescribeFailedCards(t *testing.T) {
	ctx := context.Background()
	gatewayPath := func(card string, status gwmodels.A2AAgentCardStatus) agentCatalogFixture {
		f := exposedAgentFixture()
		f.card = &gwmodels.A2AAgentCard{Card: json.RawMessage(card), Status: status}
		return f
	}
	directPath := func(card string, status gwmodels.A2AAgentCardStatus) agentCatalogFixture {
		f := exposedAgentFixture()
		f.proxyErr = gwrepo.ErrA2AProxyNotFound
		f.card = &gwmodels.A2AAgentCard{
			Source: gwmodels.A2AAgentCardSourceExternal, SourceURL: "https://agent.example.com/.well-known/agent-card.json",
			Card: json.RawMessage(card), Status: status,
		}
		return f
	}
	const agentOwnCopy = `{"supportedInterfaces":[{"url":"https://agent.internal/triage","protocolBinding":"JSONRPC"}]}`
	for _, tc := range []struct {
		name    string
		fixture agentCatalogFixture
		want    error
		direct  bool
	}{
		{"gateway, failed, empty", gatewayPath("", gwmodels.A2AAgentCardStatusFailed), agentcatalogv1.ErrCardFailed, false},
		{"gateway, failed, the agent's own copy", gatewayPath(agentOwnCopy, gwmodels.A2AAgentCardStatusFailed), agentcatalogv1.ErrCardFailed, false},
		{"gateway, pending, empty", gatewayPath("", gwmodels.A2AAgentCardStatusPending), agentcatalogv1.ErrCardNotReady, false},
		{"gateway, pending, the agent's own copy", gatewayPath(agentOwnCopy, gwmodels.A2AAgentCardStatusPending), agentcatalogv1.ErrCardNotReady, false},
		{"direct, failed, empty", directPath("", gwmodels.A2AAgentCardStatusFailed), agentcatalogv1.ErrCardFailed, true},
		{"direct, failed, the gateway's stale copy", directPath(gatewayCard, gwmodels.A2AAgentCardStatusFailed), agentcatalogv1.ErrCardFailed, true},
		{"direct, pending, empty", directPath("", gwmodels.A2AAgentCardStatusPending), agentcatalogv1.ErrCardNotReady, true},
		{"direct, pending, the gateway's stale copy", directPath(gatewayCard, gwmodels.A2AAgentCardStatusPending), agentcatalogv1.ErrCardNotReady, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.fixture.catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if errors.Is(tc.want, agentcatalogv1.ErrCardFailed) && errors.Is(err, agentcatalogv1.ErrCardNotReady) {
				t.Errorf("a failed card is not also not-ready")
			}
			if got == nil || got.ID != catalogTestAgent || got.CardURL == "" || got.Card != nil || got.Direct != tc.direct {
				t.Errorf("want the agent with its card URL and no card, got %+v", got)
			}
		})
	}
	t.Run("a fetched card is listed whatever an old status said", func(t *testing.T) {
		got, err := gatewayPath(gatewayCard, gwmodels.A2AAgentCardStatusFetched).catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
		if err != nil || string(got.Card) != gatewayCard {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
	t.Run("no card row: not ready on the gateway, not exposed directly", func(t *testing.T) {
		f := exposedAgentFixture()
		f.cardErr = gwrepo.ErrA2AAgentCardNotFound
		if _, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage"); !errors.Is(err, agentcatalogv1.ErrCardNotReady) {
			t.Errorf("gateway: err = %v, want ErrCardNotReady", err)
		}
		f.proxyErr = gwrepo.ErrA2AProxyNotFound
		if _, err := f.catalog().Describe(ctx, catalogTestOrg, "finance", "triage"); !errors.Is(err, agentcatalogv1.ErrNotExposed) {
			t.Errorf("direct: err = %v, want ErrNotExposed", err)
		}
	})
}

// The gateway serves an agent at its vhost plus "/<agent name>": a card on the gateway's host but
// under another path is not the gateway's copy.
func TestAgentCatalogCardServedByTheGatewaysPath(t *testing.T) {
	ctx := context.Background()
	gatewayPath := func(card string) agentCatalogFixture {
		f := exposedAgentFixture()
		f.card = &gwmodels.A2AAgentCard{Card: json.RawMessage(card), CardHash: "h1"}
		return f
	}
	directPath := func(card string) agentCatalogFixture {
		f := exposedAgentFixture()
		f.proxyErr = gwrepo.ErrA2AProxyNotFound
		f.card = &gwmodels.A2AAgentCard{
			Source: gwmodels.A2AAgentCardSourceExternal, SourceURL: "https://gw.example.com/other/.well-known/agent-card.json",
			Card: json.RawMessage(card), CardHash: "h2",
		}
		return f
	}
	iface := func(urls ...string) string {
		out := `{"name":"Invoice Triage","supportedInterfaces":[`
		for i, u := range urls {
			if i > 0 {
				out += ","
			}
			out += `{"url":"` + u + `","protocolBinding":"JSONRPC"}`
		}
		return out + "]}"
	}
	for _, tc := range []struct {
		name string
		card string
		want error
	}{
		{"the gateway's path", iface("https://gw.example.com/triage"), nil},
		{"the gateway's path with a slash", iface("https://gw.example.com/triage/"), nil},
		{"under the gateway's path", iface("https://gw.example.com/triage/v1", "https://gw.example.com/triage/rest"), nil},
		{"another path on the gateway's host", iface("https://gw.example.com/other"), agentcatalogv1.ErrCardNotReady},
		{"a path that only starts like the gateway's", iface("https://gw.example.com/triage-v2"), agentcatalogv1.ErrCardNotReady},
		{"one interface off the path", iface("https://gw.example.com/triage", "https://gw.example.com/other"), agentcatalogv1.ErrCardNotReady},
	} {
		t.Run("gateway, "+tc.name, func(t *testing.T) {
			got, err := gatewayPath(tc.card).catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.want == nil && string(got.Card) != tc.card {
				t.Errorf("card not listed: %+v", got)
			}
		})
	}
	t.Run("direct, an agent on the gateway's host under another path is its own card", func(t *testing.T) {
		card := iface("https://gw.example.com/other/a2a")
		got, err := directPath(card).catalog().Describe(ctx, catalogTestOrg, "finance", "triage")
		if err != nil {
			t.Fatalf("Describe: %v, want the card ready", err)
		}
		if !got.Direct || got.URL != "https://gw.example.com/other/a2a" || string(got.Card) != card {
			t.Errorf("want the agent's own card and URL, got %+v", got)
		}
	})
	t.Run("direct, still the gateway's copy under its path", func(t *testing.T) {
		if _, err := directPath(iface("https://gw.example.com/triage/v1")).catalog().Describe(ctx, catalogTestOrg, "finance", "triage"); !errors.Is(err, agentcatalogv1.ErrCardNotReady) {
			t.Fatalf("err = %v, want ErrCardNotReady", err)
		}
	})
	t.Run("the gateway list fails", func(t *testing.T) {
		f := exposedAgentFixture()
		c := f.catalog()
		down := errors.New("db down")
		c.gateways = &gwrepomocks.GatewayRepositoryMock{
			ListWithFiltersCtxFunc: func(context.Context, gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) { return nil, down },
		}
		if got, err := c.Describe(ctx, catalogTestOrg, "finance", "triage"); !errors.Is(err, down) || got != nil {
			t.Fatalf("got %+v, %v; want the error", got, err)
		}
	})
	t.Run("the request's context reaches the gateway query", func(t *testing.T) {
		type key struct{}
		reqCtx := context.WithValue(ctx, key{}, "request")
		f := exposedAgentFixture()
		c := f.catalog()
		seen := false
		c.gateways = &gwrepomocks.GatewayRepositoryMock{
			ListWithFiltersCtxFunc: func(qctx context.Context, _ gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
				seen = qctx.Value(key{}) == "request"
				return []*gwmodels.Gateway{f.gateway}, nil
			},
		}
		if _, err := c.Describe(reqCtx, catalogTestOrg, "finance", "triage"); err != nil {
			t.Fatalf("Describe: %v", err)
		}
		if !seen {
			t.Error("the gateway query did not get the request's context")
		}
	})
}
