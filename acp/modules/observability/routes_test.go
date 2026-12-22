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
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/observability/obsproto"
)

func TestAgentSetupReadsBothURLs(t *testing.T) {
	got, err := agentSetup(func(string) string { return "" })
	if err != nil || got != (AgentSetup{Plane: setupNone}) {
		t.Errorf("unset = %+v, %v; want no shared plane", got, err)
	}
	set := map[string]string{
		"otlp_endpoint": "https://otel.example.com/", "controller_url": "https://traces.example.com:8443/q/",
		"gateway_otlp_endpoint": "https://gateway-otel.example.com:4319/",
	}
	got, err = agentSetup(func(k string) string { return set[k] })
	if err != nil || got != (AgentSetup{
		Plane: setupShared, OTLPEndpoint: "https://otel.example.com", ControllerURL: "https://traces.example.com:8443/q",
		GatewayOTLPEndpoint: "https://gateway-otel.example.com:4319",
	}) {
		t.Errorf("set = %+v, %v; want them with no trailing slash", got, err)
	}
}

// A shared plane needs both its addresses, and the gateways' address only with them.
func TestAgentSetupRefusesHalfASharedPlane(t *testing.T) {
	for _, set := range []map[string]string{
		{"otlp_endpoint": "http://localhost:4318"},
		{"controller_url": "http://localhost:9098"},
		{"gateway_otlp_endpoint": "http://otel-collector:4319"},
		{"otlp_endpoint": "http://localhost:4318", "gateway_otlp_endpoint": "http://otel-collector:4319"},
	} {
		if got, err := agentSetup(func(k string) string { return set[k] }); err == nil || strings.Contains(err.Error(), "://") {
			t.Errorf("%v: %+v, %v; want a refusal naming the settings and not the URLs", set, got, err)
		}
	}
}

// The setup names the gateways' collector address only when it is set, and says there is no plane when none serves the organization.
func TestSetupNamesTheGatewayAddressOnlyWhenSet(t *testing.T) {
	both := map[string]string{"otlp_endpoint": "http://localhost:4318", "controller_url": "http://localhost:9098"}
	for _, tc := range []struct {
		set  map[string]string
		gw   string
		want string
	}{
		{both, "", `{"plane":"shared","otlpEndpoint":"http://localhost:4318","controllerUrl":"http://localhost:9098","connected":false}`},
		{both, "http://otel-collector:4319", `{"plane":"shared","otlpEndpoint":"http://localhost:4318","controllerUrl":"http://localhost:9098","gatewayOtlpEndpoint":"http://otel-collector:4319","connected":false}`},
		{nil, "", `{"plane":"none"}`},
	} {
		shared, err := agentSetup(func(k string) string {
			if k == "gateway_otlp_endpoint" {
				return tc.gw
			}
			return tc.set[k]
		})
		if err != nil {
			t.Fatal(err)
		}
		db := queueDB(t)
		h := newHub(func() *gorm.DB { return db }, slog.New(slog.DiscardHandler), nil)
		h.shared = shared.Plane == setupShared
		setup := setupRoute{shared: shared, db: h.db, hub: h, log: h.log}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/observability/setup", nil)
		setup.getSetup(rec, req.WithContext(modkit.WithOrgID(req.Context(), orgA)))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != tc.want {
			t.Errorf("gateway_otlp_endpoint=%q: %d %s, want %s", tc.gw, rec.Code, got, tc.want)
		}
	}
}

// The setup says whether the shared plane is connected, so the console does not promise traces no plane keeps.
func TestSetupSaysWhetherTheSharedPlaneIsConnected(t *testing.T) {
	shared := AgentSetup{Plane: setupShared, OTLPEndpoint: "http://localhost:4318", ControllerURL: "http://localhost:9098"}
	db := queueDB(t)
	h := newHub(func() *gorm.DB { return db }, slog.New(slog.DiscardHandler), nil)
	h.shared = true
	setup := setupRoute{shared: shared, db: h.db, hub: h, log: h.log}
	ctx := context.Background()

	got, err := setup.of(ctx, orgA)
	require.NoError(t, err)
	require.NotNil(t, got.Connected)
	assert.False(t, *got.Connected, "no plane has connected")

	h.mark(ctx, obsproto.SharedPlane, true)
	got, err = setup.of(ctx, orgA)
	require.NoError(t, err)
	require.NotNil(t, got.Connected)
	assert.True(t, *got.Connected, "the shared plane was just seen")
	got.Connected = nil
	assert.Equal(t, shared, got, "the addresses are the shared plane's either way")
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
		{"http://localhost:65536", ""},
		{"http://localhost:0", ""},
		{"http://:4319", ""},
		{"http://otel-collector:4319/v1/traces", ""},
		{"https://user:s3cret@gateway-otel.example.com:4319", ""},
		{"https://gateway-otel.example.com:4319?token=s3cret", ""},
		{"https://gateway-otel.example.com:4319#s3cret", ""},
	} {
		got, err := gatewayEndpoint(func(string) string { return tc.value })
		switch {
		case tc.want != "" && (err != nil || got != tc.want):
			t.Errorf("gateway_otlp_endpoint=%q: %q, %v, want %q", tc.value, got, err, tc.want)
		case tc.want == "" && (err == nil || !strings.Contains(err.Error(), envName("gateway_otlp_endpoint")) || strings.Contains(err.Error(), "s3cret")):
			t.Errorf("gateway_otlp_endpoint=%q: %v, want a refusal naming the setting and not the URL", tc.value, err)
		}
	}
}

func TestBaseURLRefusals(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"controller_url", "traces.example.com"},
		{"controller_url", "ftp://traces.example.com"},
		{"controller_url", "https://user:s3cret@traces.example.com"},
		{"controller_url", "https://traces.example.com/?token=s3cret"},
		{"controller_url", "https://traces.example.com/#s3cret"},
		{"otlp_endpoint", "http://localhost:4318/v1/traces"},
	} {
		_, err := baseURL(func(string) string { return tc.value }, tc.key)
		if err == nil || !strings.Contains(err.Error(), envName(tc.key)) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s=%q: %v, want a refusal naming the setting and not the URL", tc.key, tc.value, err)
		}
	}
}

func TestControllerURLIsHTTPSUnlessOnThisMachine(t *testing.T) {
	for _, tc := range []struct {
		value string
		ok    bool
	}{
		{"http://localhost:9098", true},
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
		got, err := baseURL(func(string) string { return tc.value }, "controller_url")
		switch {
		case tc.ok && (err != nil || got == ""):
			t.Errorf("controller_url=%q: %q, %v, want it accepted", tc.value, got, err)
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), envName("controller_url")) || strings.Contains(err.Error(), "://")):
			t.Errorf("controller_url=%q: %v, want a refusal naming the setting and not the URL", tc.value, err)
		}
	}
	// Agents may reach the collector over http inside a private network.
	if _, err := baseURL(func(string) string { return "http://collector.internal:4318" }, "otlp_endpoint"); err != nil {
		t.Errorf("otlp_endpoint over http to another host: %v, want it accepted", err)
	}
}
