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

package portalclient

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const testCard = `{"name":"Invoice Triage","supportedInterfaces":[{"url":"https://gw/triage","protocolBinding":"JSONRPC"}]}`

func testAgentListing() AgentListing {
	return AgentListing{
		Listing: Listing{
			Handle: "finance-triage", DisplayName: "Invoice Triage", Version: "v1.2.0",
			Description: "Flags invoice problems.", AgentVisibility: "VISIBLE",
			Tags: []string{"finance"}, Labels: []string{"default"},
			Owners:        Owners{BusinessOwner: "AP team", BusinessOwnerEmail: "ap@example.com"},
			ProductionURL: "https://gw/triage",
		},
		ReferenceID: "8b1f2c3e-5d4a-4e7b-9c10-2a6f3e9d1b77",
		CardURL:     "https://gw/triage/.well-known/agent-card.json",
		Card:        []byte(testCard),
	}
}

// readAgentUpload reads an /agents upload: the document and, when sent, the card.
func readAgentUpload(t *testing.T, r *http.Request) (map[string]any, []byte) {
	t.Helper()
	require.NoError(t, r.ParseMultipartForm(1<<20))
	meta, header, err := r.FormFile("metadata")
	require.NoError(t, err)
	assert.Equal(t, "agent.yaml", header.Filename)
	raw, _ := io.ReadAll(meta)
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	card, cardHeader, err := r.FormFile("a2aDefinition")
	if err != nil {
		return doc, nil
	}
	assert.Equal(t, "agent-card.json", cardHeader.Filename)
	assert.Equal(t, "application/json", cardHeader.Header.Get("Content-Type"))
	body, _ := io.ReadAll(card)
	return doc, body
}

func TestCreateAgentSendsDocumentAndCard(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api-portal/api/v0.9/agents", r.URL.Path)
		assert.Equal(t, testAuth, r.Header.Get("Authorization"))
		doc, card := readAgentUpload(t, r)
		assert.Equal(t, "api-portal.api-platform.wso2.com/v1alpha1", doc["apiVersion"])
		assert.Equal(t, "Agent", doc["kind"])
		assert.Equal(t, map[string]any{"name": "finance-triage"}, doc["metadata"])
		assert.Equal(t, map[string]any{
			"types":           []any{"API"},
			"displayName":     "Invoice Triage",
			"version":         "v1.2.0",
			"description":     "Flags invoice problems.",
			"referenceId":     "8b1f2c3e-5d4a-4e7b-9c10-2a6f3e9d1b77",
			"status":          "PUBLISHED",
			"agentVisibility": "VISIBLE",
			"labels":          []any{"default"},
			"tags":            []any{"finance"},
			"businessInformation": map[string]any{
				"businessOwner": "AP team", "businessOwnerEmail": "ap@example.com",
			},
			"interfaces": []any{map[string]any{
				"type":      "A2A",
				"cardUrl":   "https://gw/triage/.well-known/agent-card.json",
				"endpoints": map[string]any{"productionUrl": "https://gw/triage"},
			}},
		}, doc["spec"])
		assert.JSONEq(t, testCard, string(card))
		w.WriteHeader(http.StatusCreated)
	})
	require.NoError(t, c.CreateAgent(context.Background(), target(srv), testAgentListing()))
}

func TestAgentDocumentLeavesOutEmptyOptionalFields(t *testing.T) {
	// The portal rejects unknown fields and reads an empty list as absent, but
	// an empty labels list would still leave the listing out of every view.
	doc, err := agentDocument(AgentListing{Listing: Listing{Handle: "a", ProductionURL: "https://gw/a"}})
	require.NoError(t, err)
	var parsed map[string]any
	require.NoError(t, yaml.Unmarshal(doc, &parsed))
	assert.Equal(t, map[string]any{
		"types":           []any{"API"},
		"status":          "PUBLISHED",
		"agentVisibility": "VISIBLE",
		"interfaces": []any{map[string]any{
			"type": "A2A", "endpoints": map[string]any{"productionUrl": "https://gw/a"},
		}},
	}, parsed["spec"])
}

func TestUpdateAgentWithoutCardKeepsTheStoredOne(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPut, r.Method)
		assert.Equal(t, "/api-portal/api/v0.9/agents/finance-triage", r.URL.Path)
		doc, card := readAgentUpload(t, r)
		assert.Nil(t, card, "no a2aDefinition part")
		assert.Equal(t, "DEPRECATED", doc["spec"].(map[string]any)["status"])
		w.WriteHeader(http.StatusOK)
	})
	l := testAgentListing()
	l.Card, l.Status = nil, "DEPRECATED"
	require.NoError(t, c.UpdateAgent(context.Background(), target(srv), l))
}

func TestAgentRejectionsAreClassified(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api-portal/api/v0.9/agents":
			w.WriteHeader(http.StatusNotFound) // agents are off on the portal
		default:
			w.WriteHeader(http.StatusForbidden) // the key lacks the agent scopes
		}
	})
	err := c.CreateAgent(context.Background(), target(srv), testAgentListing())
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureRejected, portalErr.Failure)
	assert.Equal(t, http.StatusNotFound, portalErr.StatusCode)

	err = c.UpdateAgent(context.Background(), target(srv), testAgentListing())
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, FailureUnauthorized, portalErr.Failure)
}

func TestAgentListingsShareTheGenericCalls(t *testing.T) {
	var paths []string
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusOK)
	})
	ctx := context.Background()
	_, err := c.Exists(ctx, target(srv), Agent, "finance-triage")
	require.NoError(t, err)
	existed, err := c.Delete(ctx, target(srv), Agent, "finance-triage")
	require.NoError(t, err)
	assert.True(t, existed)
	require.NoError(t, c.PutContent(ctx, target(srv), Agent, "finance-triage", []byte("zip")))
	assert.Equal(t, []string{
		"GET /api-portal/api/v0.9/agents/finance-triage",
		"DELETE /api-portal/api/v0.9/agents/finance-triage",
		"PUT /api-portal/api/v0.9/agents/finance-triage/assets",
	}, paths)
}

// Serves asks the kind's collection for one listing: a portal with the kind off answers 404.
func TestServes(t *testing.T) {
	status := http.StatusOK
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api-portal/api/v0.9/agents", r.URL.Path)
		assert.Equal(t, "1", r.URL.Query().Get("limit"))
		assert.Equal(t, testAuth, r.Header.Get("Authorization"))
		w.WriteHeader(status)
	})
	ok, err := c.Serves(context.Background(), target(srv), Agent)
	require.NoError(t, err)
	assert.True(t, ok, "200: agents are on")

	status = http.StatusNotFound
	ok, err = c.Serves(context.Background(), target(srv), Agent)
	require.NoError(t, err, "404 is an answer, not a failure")
	assert.False(t, ok, "404: agents are off")

	status = http.StatusForbidden
	ok, err = c.Serves(context.Background(), target(srv), Agent)
	assert.False(t, ok)
	var portalErr *Error
	require.ErrorAs(t, err, &portalErr)
	assert.Equal(t, http.StatusForbidden, portalErr.StatusCode)
}
