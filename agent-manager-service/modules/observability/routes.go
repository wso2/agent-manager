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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// The data plane's addresses unless configured: the development stack's
// ports on the host.
var (
	defaultOTLPEndpoint = "http://localhost:4318"
	defaultQueryURL     = "http://localhost:9098"
)

// controlSettings are the keys the control part reads.
var controlSettings = []modkit.Setting{
	{Key: "otlp-endpoint", Default: defaultOTLPEndpoint, Description: "The OTLP/HTTP base URL agents send traces to, without /v1/traces: the OTel collector's, as the Set up agent drawer shows it (GET /api/v1/observability/setup). An http(s) URL with no login, query or fragment."},
	{Key: "query-url", Default: defaultQueryURL, Description: "observability-query's URL as browsers and amctl reach it, where they read traces with the user's sign-in token (GET /api/v1/observability/setup). A URL with no login, query or fragment: https, or http only when its host is this machine (localhost, a name ending in .localhost, or a loopback address). amp-api does not start with plain http to another host."},
	{Key: "gateway-otlp-endpoint", Description: "The OTel collector's OTLP/gRPC address as AI gateways reach it, its port 4319: http://<host>:<port>, or https:// when TLS is in front of it, with no path, login, query or fragment (GET /api/v1/observability/setup). amp-api sends it, with a gateway key, to each gateway controller that accepts it. Unset, the setup leaves it out and gateways keep their own settings."},
}

// baseURL is the URL setting key holds, or def when it is unset, with no
// trailing slash. An error names the setting, never the URL.
func baseURL(config func(string) string, key, def string) (string, error) {
	raw := config(key)
	if raw == "" {
		return def, nil
	}
	u, err := checkBaseURL(key, raw)
	if err != nil {
		return "", fmt.Errorf("observability: %s %w", envName(key), err)
	}
	return u, nil
}

// checkBaseURL is raw, a URL as setting key holds it, with no trailing
// slash. The error says what is wrong, never the URL; an empty fragment is a
// fragment too.
func checkBaseURL(key, raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", errors.New("must be an http(s) URL with no login, query or fragment")
	}
	if key == "otlp-endpoint" && strings.HasSuffix(u.Path, "/v1/traces") {
		return "", errors.New("must be the base URL, without /v1/traces")
	}
	if key == "query-url" && u.Scheme != "https" && !onThisMachine(u.Hostname()) {
		return "", errors.New("must be https unless its host is this machine: localhost, a .localhost name or a loopback address")
	}
	return u.String(), nil
}

// onThisMachine reports whether host is localhost, a .localhost name or a loopback IP.
func onThisMachine(host string) bool {
	host = strings.ToLower(host)
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// envName is a module setting's environment variable.
func envName(key string) string {
	return "MODULE_OBSERVABILITY_" + strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(key))
}

// gatewayEndpoint is the gateway-otlp-endpoint setting, "" when unset: an
// http(s) URL with a host and port and nothing else. An error names the
// setting, never the URL.
func gatewayEndpoint(config func(string) string) (string, error) {
	const key = "gateway-otlp-endpoint"
	raw := config(key)
	if raw == "" {
		return "", nil
	}
	u, err := checkGatewayURL(raw)
	if err != nil {
		return "", fmt.Errorf("observability: %s %w", envName(key), err)
	}
	return u, nil
}

// checkGatewayURL is raw, a gateway collector address, with no trailing
// slash. The error says what is wrong, never the URL.
func checkGatewayURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Port() == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", errors.New("must be http(s)://<host>:<port>, with no path, login, query or fragment")
	}
	return u.String(), nil
}

// AgentSetup is where agents and gateways send traces and where traces are
// read. Plane says whose plane that is: the shared one the settings name, or
// the organization's own, when SharedQueryURL is where its older traces are
// read.
type AgentSetup struct {
	OTLPEndpoint        string `json:"otlpEndpoint"`
	QueryURL            string `json:"queryUrl"`
	GatewayOTLPEndpoint string `json:"gatewayOtlpEndpoint,omitempty"`
	Plane               string `json:"plane"`
	SharedQueryURL      string `json:"sharedQueryUrl,omitempty"`
}

// agentSetup reads the trace endpoints and the query URL from config.
func agentSetup(config func(string) string) (AgentSetup, error) {
	otlp, err := baseURL(config, "otlp-endpoint", defaultOTLPEndpoint)
	if err != nil {
		return AgentSetup{}, err
	}
	query, err := baseURL(config, "query-url", defaultQueryURL)
	if err != nil {
		return AgentSetup{}, err
	}
	gateway, err := gatewayEndpoint(config)
	if err != nil {
		return AgentSetup{}, err
	}
	return AgentSetup{OTLPEndpoint: otlp, QueryURL: query, GatewayOTLPEndpoint: gateway, Plane: sharedPlane}, nil
}

// observabilityControlRoutes mounts the module's routes for signed-in users.
func observabilityControlRoutes(rt modkit.Runtime, setup setupRoute, keys keyRequests, p planes) {
	// Any signed-in user of the organization, as the Set up agent drawer needs.
	rt.Handle(http.MethodGet, "/observability/setup", "", setup.getSetup)
	// A credential: the core's agent key permission, recorded before it runs.
	rt.Handle(http.MethodPost, "/observability/agents/{agentName}/span-key", permAgentTokenManage, keys.createSpanKey,
		modkit.Audit(auditSpanKeyCreate), modkit.AuditFailClosed())
	// The organization's own plane: its admin's alone. A credential is
	// recorded before it is made or revoked.
	rt.Handle(http.MethodGet, "/observability/plane", PermPlaneManage, p.getPlane)
	rt.Handle(http.MethodPost, "/observability/plane", PermPlaneManage, p.connect,
		modkit.Audit(auditPlaneCreate), modkit.AuditFailClosed())
	rt.Handle(http.MethodPost, "/observability/plane/rotate-credential", PermPlaneManage, p.rotate,
		modkit.Audit(auditPlaneRotate), modkit.AuditFailClosed())
	rt.Handle(http.MethodDelete, "/observability/plane", PermPlaneManage, p.disconnect,
		modkit.Audit(auditPlaneDelete), modkit.AuditFailClosed())
}

// setupRoute serves GET /observability/setup: the settings' shared plane,
// or the caller's organization's own.
type setupRoute struct {
	shared AgentSetup
	db     func() *gorm.DB
	log    *slog.Logger
}

// getSetup serves GET /observability/setup: the caller's organization's own
// plane when it connected one, else the shared plane.
func (s setupRoute) getSetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, err := findPlane(ctx, s.db(), modkit.OrgID(ctx))
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeJSON(w, http.StatusOK, s.shared)
	case err != nil:
		s.log.ErrorContext(ctx, "observability: reading the organization's plane failed", "org", modkit.OrgID(ctx), "error", err)
		writeError(w, http.StatusInternalServerError, "reading the organization's plane failed")
	default:
		writeJSON(w, http.StatusOK, AgentSetup{
			OTLPEndpoint: row.OTLPEndpoint, QueryURL: row.QueryURL, GatewayOTLPEndpoint: row.GatewayOTLPEndpoint,
			Plane: ownPlane, SharedQueryURL: s.shared.QueryURL,
		})
	}
}

// writeJSON writes v with status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError writes an error body with status.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": http.StatusText(status), "message": msg})
}
