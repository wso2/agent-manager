// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The registry list reads only the agents' release bindings: OpenChoreo is asked for the
// bindings whose component label is one of the agents' names, a batch of names per query, and
// each query's pages are followed to the end.
func TestListAgentDeploymentStates_ReadsOnlyTheAgentsBindings(t *testing.T) {
	agentNames := make([]string, 120) // three batches: 50, 50 and 20 names
	for i := range agentNames {
		agentNames[i] = fmt.Sprintf("agent-%03d", i)
	}

	var mu sync.Mutex
	var selectors []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/namespaces/default/releasebindings", r.URL.Path)
		selector := r.URL.Query().Get("labelSelector")
		cursor := r.URL.Query().Get("cursor")
		mu.Lock()
		if cursor == "" {
			selectors = append(selectors, selector)
		}
		mu.Unlock()

		// The selector names the batch: "openchoreo.dev/component in (a,b,...)".
		require.True(t, strings.HasPrefix(selector, "openchoreo.dev/component in ("), selector)
		names := strings.Split(strings.TrimSuffix(strings.TrimPrefix(selector, "openchoreo.dev/component in ("), ")"), ",")
		// Two pages per query: the first half of the batch, then the rest.
		half := len(names) / 2
		page, next := names[:half], "page-2"
		if cursor == "page-2" {
			page, next = names[half:], ""
		}
		items := make([]map[string]any, len(page))
		for i, name := range page {
			items[i] = map[string]any{
				"metadata": map[string]any{"name": name + "-development"},
				"spec": map[string]any{
					"owner":       map[string]any{"projectName": "proj1", "componentName": name},
					"environment": "development",
				},
			}
		}
		pagination := map[string]any{}
		if next != "" {
			pagination["nextCursor"] = next
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"items": items, "pagination": pagination}))
	})
	c := newTestClient(t, handler)

	states, err := c.ListAgentDeploymentStates(context.Background(), "acme", agentNames)

	require.NoError(t, err)
	assert.Len(t, selectors, 3, "one query per batch of 50 names")
	got := make([]string, len(states))
	for i, state := range states {
		got[i] = state.AgentName
		assert.Equal(t, "development", state.EnvironmentName)
	}
	sort.Strings(got)
	assert.Equal(t, agentNames, got, "every page of every batch is read, each binding once")
}

// No agents means no bindings to read, and no call to OpenChoreo.
func TestListAgentDeploymentStates_NoAgentsMakesNoCall(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected call to %s", r.URL.Path)
	}))

	states, err := c.ListAgentDeploymentStates(context.Background(), "acme", nil)

	require.NoError(t, err)
	assert.Empty(t, states)
}
