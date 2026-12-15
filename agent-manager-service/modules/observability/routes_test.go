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

package observability

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

func TestAgentSetupReadsBothURLs(t *testing.T) {
	got, err := agentSetup(func(string) string { return "" })
	if err != nil || got != (AgentSetup{OTLPEndpoint: defaultOTLPEndpoint, QueryURL: defaultQueryURL, Plane: sharedPlane}) {
		t.Errorf("defaults = %+v, %v", got, err)
	}
	set := map[string]string{
		"otlp-endpoint": "https://otel.example.com/", "query-url": "https://traces.example.com:8443/q/",
		"gateway-otlp-endpoint": "https://gateway-otel.example.com:4319/",
	}
	got, err = agentSetup(func(k string) string { return set[k] })
	if err != nil || got != (AgentSetup{
		OTLPEndpoint: "https://otel.example.com", QueryURL: "https://traces.example.com:8443/q",
		GatewayOTLPEndpoint: "https://gateway-otel.example.com:4319", Plane: sharedPlane,
	}) {
		t.Errorf("set = %+v, %v; want them with no trailing slash", got, err)
	}
}

// The setup names the gateways' collector address only when it is set.
func TestSetupNamesTheGatewayAddressOnlyWhenSet(t *testing.T) {
	db := queueDB(t)
	for _, tc := range []struct{ value, want string }{
		{"", `{"otlpEndpoint":"http://localhost:4318","queryUrl":"http://localhost:9098","plane":"shared"}`},
		{"http://otel-collector:4319", `{"otlpEndpoint":"http://localhost:4318","queryUrl":"http://localhost:9098","gatewayOtlpEndpoint":"http://otel-collector:4319","plane":"shared"}`},
	} {
		setup, err := agentSetup(func(k string) string {
			if k == "gateway-otlp-endpoint" {
				return tc.value
			}
			return ""
		})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/observability/setup", nil)
		route := setupRoute{shared: setup, db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
		route.getSetup(rec, r.WithContext(modkit.WithOrgID(r.Context(), orgA)))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != tc.want {
			t.Errorf("gateway-otlp-endpoint=%q: %d %s, want %s", tc.value, rec.Code, got, tc.want)
		}
	}
}

func TestGatewayEndpointIsHostAndPortOnly(t *testing.T) {
	for _, tc := range []struct {
		value, want string
	}{
		{"http://otel-collector:4319", "http://otel-collector:4319"},
		{"https://gateway-otel.example.com:443/", "https://gateway-otel.example.com:443"},
		{"http://10.0.0.5:4319", "http://10.0.0.5:4319"},
		{"http://[2001:db8::1]:4319", "http://[2001:db8::1]:4319"},
		{"otel-collector:4319", ""},
		{"grpc://otel-collector:4319", ""},
		{"http://otel-collector", ""},
		{"http://:4319", ""},
		{"http://otel-collector:4319/v1/traces", ""},
		{"https://user:s3cret@gateway-otel.example.com:4319", ""},
		{"https://gateway-otel.example.com:4319?token=s3cret", ""},
		{"https://gateway-otel.example.com:4319#s3cret", ""},
		{"https://gateway-otel.example.com:4319#", ""},
	} {
		got, err := gatewayEndpoint(func(string) string { return tc.value })
		switch {
		case tc.want != "" && (err != nil || got != tc.want):
			t.Errorf("gateway-otlp-endpoint=%q: %q, %v, want %q", tc.value, got, err, tc.want)
		case tc.want == "" && (err == nil || !strings.Contains(err.Error(), envName("gateway-otlp-endpoint")) || strings.Contains(err.Error(), "s3cret")):
			t.Errorf("gateway-otlp-endpoint=%q: %v, want a refusal naming the setting and not the URL", tc.value, err)
		}
	}
}

func TestBaseURLRefusals(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"query-url", "traces.example.com"},
		{"query-url", "ftp://traces.example.com"},
		{"query-url", "https://user:s3cret@traces.example.com"},
		{"query-url", "https://traces.example.com/?token=s3cret"},
		{"query-url", "https://traces.example.com/#s3cret"},
		{"query-url", "https://traces.example.com/#"},
		{"otlp-endpoint", "https://otel.example.com/#"},
		{"otlp-endpoint", "http://localhost:4318/v1/traces"},
	} {
		_, err := baseURL(func(string) string { return tc.value }, tc.key, "")
		if err == nil || !strings.Contains(err.Error(), envName(tc.key)) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s=%q: %v, want a refusal naming the setting and not the URL", tc.key, tc.value, err)
		}
	}
}

func TestQueryURLIsHTTPSUnlessOnThisMachine(t *testing.T) {
	for _, tc := range []struct {
		value string
		ok    bool
	}{
		{defaultQueryURL, true},
		{"http://LOCALHOST:9098", true},
		{"http://127.0.0.1:9098", true},
		{"http://127.8.9.10", true},
		{"http://[::1]:9098", true},
		{"http://traces.localhost:9098", true},
		{"https://traces.example.com", true},
		{"https://10.0.0.5:8443", true},
		{"http://traces.example.com", false},
		{"HTTP://traces.example.com", false},
		{"http://10.0.0.5:9098", false},
		{"http://192.168.1.20:9098", false},
		{"http://0.0.0.0:9098", false},
		{"http://[2001:db8::1]:9098", false},
		{"http://localhost.example.com", false},
		{"http://notlocalhost:9098", false},
		{"http://:9098", false},
	} {
		got, err := baseURL(func(string) string { return tc.value }, "query-url", "")
		switch {
		case tc.ok && (err != nil || got == ""):
			t.Errorf("query-url=%q: %q, %v, want it accepted", tc.value, got, err)
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), envName("query-url")) || strings.Contains(err.Error(), "://")):
			t.Errorf("query-url=%q: %v, want a refusal naming the setting and not the URL", tc.value, err)
		}
	}
	// Agents may reach the collector over http inside a private network.
	if _, err := baseURL(func(string) string { return "http://collector.internal:4318" }, "otlp-endpoint", ""); err != nil {
		t.Errorf("otlp-endpoint over http to another host: %v, want it accepted", err)
	}
}
