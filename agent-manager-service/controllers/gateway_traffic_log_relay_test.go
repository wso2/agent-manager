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

package controllers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

const relayTestGateway = "7d0c7f8e-0000-4000-8000-00000000abcd"

func relayController(out *bytes.Buffer, handle string, err error) *gatewayInternalController {
	return &gatewayInternalController{
		ouHandleLookup: func(context.Context, string) (string, error) { return handle, err },
		trafficLogOut:  newTrafficLogRelayWriter(out),
	}
}

func relayRequest(body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/gateways/traffic-logs", strings.NewReader(body))
}

var selfHosted = gatewayIdentity{ID: relayTestGateway, OUID: "ou-1", Hosting: models.GatewayHostingSelfHosted}

func TestRelayTrafficLogLine_OrgComesFromTheTokenAndPayloadsAreDropped(t *testing.T) {
	line := `{"component":"pol","eventId":"e-1","gateway":{"id":"spoofed","organization":"another-org","environment":"prod"},` +
		`"status":200,"requestBody":"SECRET-BODY","responseHeaders":{"set-cookie":"x"},"audit_source":"control-plane",` +
		`"kubernetes":{"namespace_name":"wso2-amp"},"auth":{"type":"apikey","tokenId":"hmac-sha256:aa"}}`
	out, ok := relayTrafficLogLine([]byte(line), relayTestGateway, "acme")
	require.True(t, ok)

	assert.True(t, strings.HasPrefix(string(out), trafficLogRelayPrefix+","), "Fluent Bit routes on the exact prefix: %s", out)
	assert.NotContains(t, string(out), "\n")
	var got map[string]any
	require.NoError(t, json.Unmarshal(out, &got))
	assert.Equal(t, map[string]any{"id": relayTestGateway, "organization": "acme", "environment": "prod"}, got["gateway"])
	assert.Equal(t, "agent-manager", got["relayedBy"])
	assert.Equal(t, "e-1", got["eventId"])
	assert.Equal(t, map[string]any{"type": "apikey", "tokenId": "hmac-sha256:aa"}, got["auth"])
	for _, k := range []string{"requestBody", "responseHeaders", "audit_source", "kubernetes"} {
		assert.NotContains(t, got, k)
	}
	assert.NotContains(t, string(out), "SECRET-BODY")
	assert.NotContains(t, string(out), "another-org")
}

func TestRelayTrafficLogLine_RejectsWhatIsNotATrafficLogLine(t *testing.T) {
	for name, line := range map[string]string{
		"not JSON":           `{"component":"pol"`,
		"array":              `[{"component":"pol"}]`,
		"no component":       `{"status":200}`,
		"other component":    `{"component":"cp","status":200}`,
		"component not text": `{"component":1}`,
		"control-plane line": `{"msg":"audit","log_type":"audit","event":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, ok := relayTrafficLogLine([]byte(line), relayTestGateway, "acme")
			assert.False(t, ok)
		})
	}
}

func TestRelayTrafficLogs_WritesAcceptedLinesAndCountsTheRest(t *testing.T) {
	var out bytes.Buffer
	c := relayController(&out, "acme", nil)
	w := httptest.NewRecorder()
	body := `{"component":"pol","eventId":"e-1"}` + "\n\n" + `not json` + "\n" + `{"component":"pol","eventId":"e-2"}` + "\n"
	c.relayTrafficLogs(w, relayRequest(body), selfHosted)

	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
	var resp trafficLogRelayResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, trafficLogRelayResponse{Accepted: 2, Rejected: 1}, resp)
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	require.Len(t, lines, 2)
	for _, l := range lines {
		assert.True(t, strings.HasPrefix(l, trafficLogRelayPrefix))
		assert.Contains(t, l, `"organization":"acme"`)
	}
}

func TestRelayTrafficLogs_Refusals(t *testing.T) {
	t.Run("a managed gateway's lines are already collected", func(t *testing.T) {
		var out bytes.Buffer
		w := httptest.NewRecorder()
		managed := gatewayIdentity{ID: relayTestGateway, OUID: "ou-1", Hosting: models.GatewayHostingManaged}
		relayController(&out, "acme", nil).relayTrafficLogs(w, relayRequest(`{"component":"pol"}`), managed)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Empty(t, out.String())
	})
	t.Run("an unresolved org is retried by the sink", func(t *testing.T) {
		var out bytes.Buffer
		w := httptest.NewRecorder()
		relayController(&out, "", errors.New("thunder down")).relayTrafficLogs(w, relayRequest(`{"component":"pol"}`), selfHosted)
		assert.Equal(t, http.StatusServiceUnavailable, w.Code)
		assert.Empty(t, out.String())
	})
	t.Run("too many lines", func(t *testing.T) {
		var out bytes.Buffer
		w := httptest.NewRecorder()
		body := strings.Repeat(`{"component":"pol"}`+"\n", trafficLogRelayMaxLines+1)
		relayController(&out, "acme", nil).relayTrafficLogs(w, relayRequest(body), selfHosted)
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Empty(t, out.String(), "nothing of a refused batch is written")
	})
	t.Run("a line over the limit", func(t *testing.T) {
		var out bytes.Buffer
		w := httptest.NewRecorder()
		body := `{"component":"pol","x":"` + strings.Repeat("a", trafficLogRelayMaxLine) + `"}`
		relayController(&out, "acme", nil).relayTrafficLogs(w, relayRequest(body), selfHosted)
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Empty(t, out.String())
	})
}
