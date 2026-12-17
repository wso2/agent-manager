//go:build integration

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

package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/tests/modules/testmod"
)

// auditRecords keeps the audit records of the requests it is installed on.
type auditRecords struct {
	mu     sync.Mutex
	events []audit.Event
}

func (c *auditRecords) Record(_ context.Context, e audit.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func (c *auditRecords) RecordSync(ctx context.Context, e audit.Event) error {
	c.Record(ctx, e)
	return nil
}

func (c *auditRecords) Close(context.Context) error { return nil }

// of returns the records of action.
func (c *auditRecords) of(action string) []audit.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []audit.Event
	for _, e := range c.events {
		if string(e.Action) == action {
			out = append(out, e)
		}
	}
	return out
}

// suffixed returns the records whose action ends with suffix, for module actions whose prefix the host assigns.
func (c *auditRecords) suffixed(suffix string) []audit.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []audit.Event
	for _, e := range c.events {
		if strings.HasSuffix(string(e.Action), suffix) {
			out = append(out, e)
		}
	}
	return out
}

// A module that subscribes to llm_provider.updated gets one delivery for each
// update of a provider, carrying the provider's id.
func TestProviderEventsReachModules(t *testing.T) {
	w := newModuleWorld(t).restart(testmod.Name)
	created := decodeAs[providerDoc](t, mustCall(t, w.full, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("evented", "Evented", "openai", apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-x"), nil)))
	require.NotEmpty(t, created.Metadata.UID)

	for _, name := range []string{"Evented v2", "Evented v3"} {
		mustCall(t, w.full, http.StatusOK, http.MethodPut, providersPath("/evented"),
			providerDocument("evented", name, "openai", apiKeyEndpoint("https://api.openai.com/v1", "***REDACTED***"), nil))
	}

	updates := func() []string {
		var received []struct {
			EventType string  `json:"eventType"`
			Subject   *string `json:"subject"`
		}
		_, body := w.call(t, w.full, http.MethodGet, "/api/v1/received", nil)
		_ = json.Unmarshal(body, &received)
		var ids []string
		for _, r := range received {
			if r.EventType == modkit.EventLLMProviderUpdated && r.Subject != nil {
				ids = append(ids, *r.Subject)
			}
		}
		return ids
	}
	eventually(t, "two provider updates", func() bool { return len(updates()) >= 2 })
	assert.Equal(t, []string{created.Metadata.UID, created.Metadata.UID}, updates(), "one delivery per update, with the provider id")
}

// A module that subscribes to the llm_provider_template events gets one delivery for each create, update and delete
// of an organization's template, naming its handle: the AI gateway module sends them on to the gateways.
func TestTemplateEventsReachModules(t *testing.T) {
	w := newModuleWorld(t).restart(testmod.Name)
	metadata := map[string]any{"endpointUrl": "https://llm.internal/v1"}
	mustCall(t, w.full, http.StatusCreated, http.MethodPost, templatesPath(""),
		templateDocument("evented-tpl", "Evented", metadata))
	mustCall(t, w.full, http.StatusOK, http.MethodPut, templatesPath("/evented-tpl"),
		templateDocument("evented-tpl", "Evented v2", metadata))
	mustCall(t, w.full, http.StatusNoContent, http.MethodDelete, templatesPath("/evented-tpl"), nil)

	received := func() []string {
		var got []struct {
			EventType string  `json:"eventType"`
			Subject   *string `json:"subject"`
		}
		_, body := w.call(t, w.full, http.MethodGet, "/api/v1/received", nil)
		_ = json.Unmarshal(body, &got)
		var out []string
		for _, r := range got {
			if strings.HasPrefix(r.EventType, "llm_provider_template.") && r.Subject != nil {
				out = append(out, r.EventType+"/"+*r.Subject)
			}
		}
		return out
	}
	eventually(t, "three template events", func() bool { return len(received()) >= 3 })
	assert.ElementsMatch(t, []string{
		modkit.EventLLMProviderTemplateCreated + "/evented-tpl",
		modkit.EventLLMProviderTemplateUpdated + "/evented-tpl",
		modkit.EventLLMProviderTemplateDeleted + "/evented-tpl",
	}, received(), "one delivery per change, with the template's handle")
}

// A module reads a provider's credential through the core, which returns the
// value and records one credential read naming the module.
func TestReadCredentialIsAudited(t *testing.T) {
	records := &auditRecords{}
	w := newModuleWorldWith(t, records).restart(testmod.Name)
	mustCall(t, w.full, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("audited", "Audited", "openai",
			apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-read-me"), apiKeyEndpoint("https://sandbox.example.com", "sk-sandbox")))

	got := decodeAs[struct {
		Value string `json:"value"`
	}](t, mustCall(t, w.full, http.StatusOK, http.MethodGet, "/api/v1/llm-credentials/audited", nil))
	assert.Equal(t, "Bearer sk-read-me", got.Value)

	reads := records.of("llm_provider:credential_read")
	require.Len(t, reads, 1, "one record per read")
	assert.Equal(t, audit.ClassCredential, reads[0].Action.Class())
	assert.Equal(t, testmod.Name, reads[0].Details["module"])
	assert.Equal(t, "audited", reads[0].ResourceName)
}

// A credential read on a route with an audit action of its own accompanies that route's record rather than
// replacing it: both are written.
func TestReadCredentialKeepsTheRouteRecord(t *testing.T) {
	records := &auditRecords{}
	w := newModuleWorldWith(t, records).restart(testmod.Name)
	mustCall(t, w.full, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("fetched", "Fetched", "openai", apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-fetch-me"), nil))

	mustCall(t, w.full, http.StatusOK, http.MethodGet, "/api/v1/audited-llm-credentials/fetched", nil)

	require.Len(t, records.of("llm_provider:credential_read"), 1, "the credential read is recorded")
	var fetches []audit.Event
	eventually(t, "the route's own record", func() bool {
		fetches = records.suffixed(":credential:fetch")
		return len(fetches) == 1
	})
	assert.Equal(t, http.StatusOK, fetches[0].StatusCode)
}
