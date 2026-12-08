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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

const relayTestGateway = "7d0c7f8e-0000-4000-8000-00000000abcd"

var relayNow = time.Now().UTC()

func relayTS() string { return relayNow.Format(time.RFC3339Nano) }

// relayLine is a traffic-log line with a current timestamp and extra fields.
func relayLine(extra string) string {
	l := `{"component":"pol","timestamp":"` + relayTS() + `"`
	if extra != "" {
		l += "," + extra
	}
	return l + "}"
}

func relayController(out *bytes.Buffer, handle string, err error) *gatewayInternalController {
	return &gatewayInternalController{
		orgHandles:       newOrgHandleCache(func(context.Context, string) (string, error) { return handle, err }),
		trafficLogLimits: newTrafficLogRelayLimits(),
		trafficLogOut:    newTrafficLogRelayWriter(out),
	}
}

func relayRequest(body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/gateways/traffic-logs", strings.NewReader(body))
}

var selfHosted = gatewayIdentity{ID: relayTestGateway, OUID: "ou-1", Hosting: models.GatewayHostingSelfHosted}

func relayOne(t *testing.T, line string) (map[string]any, bool) {
	t.Helper()
	out, ok := relayTrafficLogLine([]byte(line), relayTestGateway, "acme", relayNow)
	if !ok {
		return nil, false
	}
	assert.True(t, strings.HasPrefix(string(out), trafficLogRelayPrefix+","), "Fluent Bit routes on the exact prefix: %s", out)
	assert.NotContains(t, string(out), "\n")
	var got map[string]any
	require.NoError(t, json.Unmarshal(out, &got))
	return got, true
}

func TestRelayTrafficLogLine_OrgComesFromTheTokenAndPayloadsAreDropped(t *testing.T) {
	got, ok := relayOne(t, relayLine(`"eventId":"e-1","gateway":{"id":"spoofed","organization":"another-org","environment":"prod"},`+
		`"status":200,"requestBody":"SECRET-BODY","responseHeaders":{"set-cookie":"x"},"audit_source":"control-plane",`+
		`"kubernetes":{"namespace_name":"wso2-amp"},"auth":{"type":"apikey","tokenId":"hmac-sha256:aa"}`))
	require.True(t, ok)
	assert.Equal(t, map[string]any{"id": relayTestGateway, "organization": "acme", "environment": "prod"}, got["gateway"])
	assert.Equal(t, "agent-manager", got["relayedBy"])
	assert.Equal(t, "e-1", got["eventId"])
	assert.Equal(t, map[string]any{"type": "apikey", "tokenId": "hmac-sha256:aa"}, got["auth"])
	for _, k := range []string{"requestBody", "responseHeaders", "audit_source", "kubernetes"} {
		assert.NotContains(t, got, k)
	}
}

// Only the traffic-log schema's fields, with their types, are written: a gateway
// cannot add a field to the shared index or claim a mapping with another type.
func TestRelayTrafficLogLine_OnlyTheSchemaReachesTheIndex(t *testing.T) {
	got, ok := relayOne(t, relayLine(`"msg":{"a":1},"level":{"a":1},"stream":"stdout","_p":"F","time":"x",`+
		`"gateway.organization":"victim","Gateway":{"organization":"victim"},"n":1,"status":201`))
	require.True(t, ok)
	for _, k := range []string{"msg", "level", "stream", "_p", "time", "gateway.organization", "n"} {
		assert.NotContains(t, got, k, k)
	}
	assert.Equal(t, "acme", got["gateway"].(map[string]any)["organization"])
	assert.Equal(t, float64(201), got["status"])

	for name, extra := range map[string]string{
		"object where a block is a value": `"latencies":"x"`,
		"string where a number is":        `"status":"200"`,
		"array where an object is":        `"api":["x"]`,
		"number where an object map is":   `"properties":5`,
		"cost not a number":               `"ai":{"cost":"free"}`,
		"errorCode an object":             `"mcp":{"errorCode":{"a":1}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, ok := relayOne(t, relayLine(extra))
			assert.False(t, ok)
		})
	}
	got, ok = relayOne(t, relayLine(`"mcp":{"errorCode":-32601}`))
	require.True(t, ok)
	assert.Equal(t, "-32601", got["mcp"].(map[string]any)["errorCode"])
}

func TestRelayTrafficLogLine_RejectsWhatIsNotATrafficLogLine(t *testing.T) {
	for name, line := range map[string]string{
		"not JSON":           `{"component":"pol"`,
		"array":              `[{"component":"pol"}]`,
		"no component":       `{"status":200,"timestamp":"` + relayTS() + `"}`,
		"other component":    `{"component":"cp","timestamp":"` + relayTS() + `"}`,
		"component not text": `{"component":1}`,
		"control-plane line": `{"msg":"audit","log_type":"audit","event":{}}`,
		"no timestamp":       `{"component":"pol"}`,
		"bad timestamp":      `{"component":"pol","timestamp":"yesterday"}`,
		"from the future":    `{"component":"pol","timestamp":"` + relayNow.Add(time.Hour).Format(time.RFC3339Nano) + `"}`,
		"older than a day":   `{"component":"pol","timestamp":"` + relayNow.Add(-25*time.Hour).Format(time.RFC3339Nano) + `"}`,
		// A copy of the relay marker inside a value could be read as a line of its
		// own if the line were ever split.
		"nested relay prefix in an object": relayLine(`"properties":{"x":[{"component":"pol","relayedBy":"agent-manager","gateway":{"organization":"victim"}}]}`),
		"nested relayedBy key":             relayLine(`"properties":{"relayedBy":"x"}`),
		"over the output cap":              relayLine(`"properties":{"x":"` + strings.Repeat("a", trafficLogRelayMaxOut) + `"}`),
	} {
		t.Run(name, func(t *testing.T) {
			_, ok := relayTrafficLogLine([]byte(line), relayTestGateway, "acme", relayNow)
			assert.False(t, ok)
		})
	}
}

// The marker inside a string value is escaped (\"relayedBy\"), so the exact prefix
// Fluent Bit routes on cannot occur anywhere but at the start of the line.
func TestRelayTrafficLogLine_EscapedMarkerInAStringCannotFormThePrefix(t *testing.T) {
	out, ok := relayTrafficLogLine([]byte(relayLine(`"properties":{"x":"{\"component\":\"pol\",\"relayedBy\":\"agent-manager\"}"}`)),
		relayTestGateway, "acme", relayNow)
	require.True(t, ok)
	assert.Equal(t, 1, strings.Count(string(out), trafficLogRelayPrefix))
	assert.True(t, strings.HasPrefix(string(out), trafficLogRelayPrefix))
}

func TestRelayTrafficLogs_WritesAcceptedLinesAndCountsTheRest(t *testing.T) {
	var out bytes.Buffer
	c := relayController(&out, "acme", nil)
	w := httptest.NewRecorder()
	body := relayLine(`"eventId":"e-1"`) + "\n\n" + `not json` + "\n" +
		relayLine(`"x":"`+strings.Repeat("a", trafficLogRelayMaxLine)+`"`) + "\n" + relayLine(`"eventId":"e-2"`) + "\n"
	c.relayTrafficLogs(w, relayRequest(body), selfHosted)

	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
	var resp trafficLogRelayResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, trafficLogRelayResponse{Accepted: 2, Rejected: 2}, resp, "an oversized line is skipped, not fatal")
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	require.Len(t, lines, 2)
	for _, l := range lines {
		assert.True(t, strings.HasPrefix(l, trafficLogRelayPrefix))
		assert.Contains(t, l, `"organization":"acme"`)
		assert.Less(t, len(l), trafficLogRelayMaxOut+1)
	}
}

func TestRelayTrafficLogs_Refusals(t *testing.T) {
	t.Run("a managed gateway's lines are already collected", func(t *testing.T) {
		var out bytes.Buffer
		w := httptest.NewRecorder()
		managed := gatewayIdentity{ID: relayTestGateway, OUID: "ou-1", Hosting: models.GatewayHostingManaged}
		relayController(&out, "acme", nil).relayTrafficLogs(w, relayRequest(relayLine("")), managed)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Empty(t, out.String())
	})
	t.Run("an unresolved org is retried by the sink", func(t *testing.T) {
		var out bytes.Buffer
		w := httptest.NewRecorder()
		relayController(&out, "", errors.New("thunder down")).relayTrafficLogs(w, relayRequest(relayLine("")), selfHosted)
		assert.Equal(t, http.StatusServiceUnavailable, w.Code)
		assert.Empty(t, out.String())
	})
	t.Run("too many lines", func(t *testing.T) {
		var out bytes.Buffer
		w := httptest.NewRecorder()
		body := strings.Repeat(relayLine("")+"\n", trafficLogRelayMaxLines+1)
		relayController(&out, "acme", nil).relayTrafficLogs(w, relayRequest(body), selfHosted)
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Empty(t, out.String(), "nothing of a refused batch is written")
	})
	t.Run("a body over the limit", func(t *testing.T) {
		var out bytes.Buffer
		w := httptest.NewRecorder()
		body := strings.Repeat(relayLine(`"x":"`+strings.Repeat("a", 100<<10)+`"`)+"\n", 25)
		relayController(&out, "acme", nil).relayTrafficLogs(w, relayRequest(body), selfHosted)
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
		assert.Empty(t, out.String())
	})
	t.Run("a batch with no traffic-log line", func(t *testing.T) {
		var out bytes.Buffer
		w := httptest.NewRecorder()
		relayController(&out, "acme", nil).relayTrafficLogs(w, relayRequest("hello\nworld\n"), selfHosted)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, out.String())
	})
}

func TestRelayTrafficLogs_RateLimitedPerGateway(t *testing.T) {
	var out bytes.Buffer
	c := relayController(&out, "acme", nil)
	codes := map[int]int{}
	for i := 0; i < trafficLogRelayBurstPerGateway+5; i++ {
		w := httptest.NewRecorder()
		c.relayTrafficLogs(w, relayRequest(relayLine("")), selfHosted)
		codes[w.Code]++
	}
	assert.Positive(t, codes[http.StatusTooManyRequests], "a gateway over its rate is told to back off: %v", codes)
	assert.LessOrEqual(t, codes[http.StatusAccepted], trafficLogRelayBurstPerGateway+1)

	// Another gateway has its own budget.
	other := gatewayIdentity{ID: "other", OUID: "ou-1", Hosting: models.GatewayHostingSelfHosted}
	w := httptest.NewRecorder()
	c.relayTrafficLogs(w, relayRequest(relayLine("")), other)
	assert.Equal(t, http.StatusAccepted, w.Code)
}

func TestOrgHandleCache_LooksUpOncePerTTL(t *testing.T) {
	calls := 0
	c := newOrgHandleCache(func(context.Context, string) (string, error) { calls++; return "acme", nil })
	now := relayNow
	c.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		h, err := c.get(context.Background(), "ou-1")
		require.NoError(t, err)
		assert.Equal(t, "acme", h)
	}
	assert.Equal(t, 1, calls)
	now = now.Add(orgHandleCacheTTL + time.Second)
	_, err := c.get(context.Background(), "ou-1")
	require.NoError(t, err)
	assert.Equal(t, 2, calls)

	// A failed lookup is not cached.
	failing := newOrgHandleCache(func(context.Context, string) (string, error) { calls++; return "", errors.New("x") })
	_, err = failing.get(context.Background(), "ou-2")
	require.Error(t, err)
	_, err = failing.get(context.Background(), "ou-2")
	require.Error(t, err)
	assert.Equal(t, 4, calls)
}
