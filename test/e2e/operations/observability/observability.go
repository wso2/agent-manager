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

// Package observability holds the observability module's calls: the span key
// and gateway keys on the API, spans sent to the collector, and reads from
// the plane service.
package observability

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// Setup is where the organization's agents send spans and where traces are read.
type Setup struct {
	Plane         string `json:"plane"`
	OtlpEndpoint  string `json:"otlpEndpoint"`
	ControllerURL string `json:"controllerUrl"`
}

// TraceList is the plane service's page of traces.
type TraceList struct {
	Count      int            `json:"count"`
	List       []Trace        `json:"list"`
	Pagination map[string]any `json:"pagination"`
}

// Trace is one trace in a TraceList.
type Trace struct {
	TraceID      string `json:"traceId"`
	RootSpanName string `json:"rootSpanName"`
	SpanCount    int    `json:"spanCount"`
}

// SpanList is the plane service's page of a trace's spans.
type SpanList struct {
	Count      int            `json:"count"`
	List       []Span         `json:"list"`
	Pagination map[string]any `json:"pagination"`
}

// Span is one span in a SpanList.
type Span struct {
	SpanID   string `json:"spanId"`
	SpanName string `json:"spanName"`
}

// GatewayKey is a gateway key as it is made; Key is shown only then.
type GatewayKey struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// Scope names the agent whose traces are read, and the window they started in.
type Scope struct {
	ProjectID, AgentID string
	Start, End         time.Time
}

func (s Scope) query() url.Values {
	return url.Values{
		"projectId": {s.ProjectID}, "agentId": {s.AgentID},
		"startTime": {s.Start.UTC().Format(time.RFC3339)}, "endTime": {s.End.UTC().Format(time.RFC3339)},
	}
}

var plain = &http.Client{Timeout: 30 * time.Second}

// GetSetup reads the organization's plane and its addresses.
func GetSetup(g Gomega, client *framework.ACPClient) Setup {
	return framework.CallJSON[Setup](g, client, http.MethodGet, "/api/v2/observability/setup", nil, http.StatusOK)
}

// CreateSpanKey makes a span key for an agent and returns the key.
func CreateSpanKey(g Gomega, client *framework.ACPClient, project, agent string) string {
	path := fmt.Sprintf("/api/v2/observability/agents/%s/span-key?project=%s", url.PathEscape(agent), url.QueryEscape(project))
	tok := framework.CallObj(g, client, http.MethodPost, path, framework.Obj{}, http.StatusOK)
	key := framework.Str(tok, "token")
	g.Expect(key).NotTo(BeEmpty())
	return key
}

// NewTraceID is a random OTLP trace ID.
func NewTraceID() string { return randomHex(16) }

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// SendSpan sends one span named name in trace to the collector as OTLP JSON, with key as the bearer.
func SendSpan(g Gomega, otlpEndpoint, key, trace, name string) {
	now := time.Now()
	attr := func(k, v string) map[string]any {
		return map[string]any{"key": k, "value": map[string]any{"stringValue": v}}
	}
	body := map[string]any{"resourceSpans": []any{map[string]any{
		"resource": map[string]any{"attributes": []any{attr("service.name", "e2e-observability")}},
		"scopeSpans": []any{map[string]any{"scope": map[string]any{"name": "e2e"}, "spans": []any{map[string]any{
			"traceId": trace, "spanId": randomHex(8), "name": name, "kind": 2,
			"startTimeUnixNano": strconv.FormatInt(now.Add(-time.Second).UnixNano(), 10),
			"endTimeUnixNano":   strconv.FormatInt(now.UnixNano(), 10),
			"status":            map[string]any{"code": 1},
		}}}},
	}}}
	data, err := json.Marshal(body)
	g.Expect(err).NotTo(HaveOccurred())
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(otlpEndpoint, "/")+"/v1/traces", bytes.NewReader(data))
	g.Expect(err).NotTo(HaveOccurred())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	status, text := do(g, req)
	g.Expect(status).To(Equal(http.StatusOK), "send span: %s", text)
}

// ListTraces reads an agent's traces from the plane service with a user token.
func ListTraces(g Gomega, controllerURL, token string, s Scope) TraceList {
	return readPlane[TraceList](g, controllerURL, token, "/traces?"+s.query().Encode())
}

// ListTraceSpans reads a trace's spans from the plane service with a user token.
func ListTraceSpans(g Gomega, controllerURL, token, trace string, s Scope) SpanList {
	return readPlane[SpanList](g, controllerURL, token, "/traces/"+url.PathEscape(trace)+"/spans?"+s.query().Encode())
}

func readPlane[T any](g Gomega, controllerURL, token, path string) T {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(controllerURL, "/")+"/api/v1"+path, nil)
	g.Expect(err).NotTo(HaveOccurred())
	req.Header.Set("Authorization", "Bearer "+token)
	status, text := do(g, req)
	g.Expect(status).To(Equal(http.StatusOK), "GET %s: %s", path, text)
	var out T
	g.Expect(json.Unmarshal(text, &out)).To(Succeed(), "decode %s: %s", path, text)
	return out
}

// KeyIDs reads the kid of every public key the plane serves at its keys URL.
func KeyIDs(g Gomega, controllerURL string) []string {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(controllerURL, "/")+"/keys", nil)
	g.Expect(err).NotTo(HaveOccurred())
	status, text := do(g, req)
	g.Expect(status).To(Equal(http.StatusOK), "GET /keys: %s", text)
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
		} `json:"keys"`
	}
	g.Expect(json.Unmarshal(text, &set)).To(Succeed())
	ids := make([]string, 0, len(set.Keys))
	for _, k := range set.Keys {
		ids = append(ids, k.Kid)
	}
	return ids
}

// KeyID is the kid in a JWT's header.
func KeyID(g Gomega, jwt string) string {
	head, err := base64.RawURLEncoding.DecodeString(strings.Split(jwt, ".")[0])
	g.Expect(err).NotTo(HaveOccurred())
	var h struct {
		Kid string `json:"kid"`
	}
	g.Expect(json.Unmarshal(head, &h)).To(Succeed())
	g.Expect(h.Kid).NotTo(BeEmpty(), "the key's header names no kid")
	return h.Kid
}

func gatewayKeys(gateway string) string {
	return "/api/v2/gateways/" + url.PathEscape(gateway) + "/gateway-keys"
}

// MakeGatewayKey makes a key for a gateway.
func MakeGatewayKey(g Gomega, client *framework.ACPClient, gateway string) GatewayKey {
	k := framework.CallJSON[GatewayKey](g, client, http.MethodPost, gatewayKeys(gateway), nil, http.StatusCreated)
	g.Expect(k.Key).NotTo(BeEmpty())
	return k
}

// ListGatewayKeys lists a gateway's keys as the API returns them.
func ListGatewayKeys(g Gomega, client *framework.ACPClient, gateway string) framework.Obj {
	return framework.CallObj(g, client, http.MethodGet, gatewayKeys(gateway), nil, http.StatusOK)
}

// CancelGatewayKey cancels a gateway key.
func CancelGatewayKey(g Gomega, client *framework.ACPClient, gateway, id string) {
	framework.Call(g, client, http.MethodDelete, gatewayKeys(gateway)+"/"+url.PathEscape(id), nil, http.StatusNoContent)
}

func do(g Gomega, req *http.Request) (int, []byte) {
	resp, err := plain.Do(req)
	g.Expect(err).NotTo(HaveOccurred(), "%s %s", req.Method, req.URL)
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	g.Expect(err).NotTo(HaveOccurred())
	return resp.StatusCode, text
}
