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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/observability/obsproto"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
)

// controlSettings are the keys the control part reads.
var controlSettings = []modkit.Setting{
	{Key: "otlp_endpoint", Description: "The shared plane's OTLP/HTTP base URL agents send traces to, without /v1/traces: the OTel collector's, as the console's Configure instrumentation drawer shows it (GET /api/v2/observability/setup). An http(s) URL with no login, query or fragment. Set it and controller_url to have a shared plane, which every organization that connected no plane of its own uses; leave both unset for none."},
	{Key: "controller_url", Description: "The shared plane's observability-controller URL as browsers and amctl reach it, where they read traces with the user's sign-in token (GET /api/v2/observability/setup). Its base URL, without /api/v1, with no login, query or fragment: https, or http only when its host is this machine (localhost, a name ending in .localhost, or a loopback address). acp does not start with plain http to another host. Set together with otlp_endpoint."},
	{Key: "gateway_otlp_endpoint", Description: "The shared plane's OTel collector OTLP/gRPC address as AI gateways reach it, its port 4319: http://<host>:<port>, or https:// when TLS is in front of it, with no path, login, query or fragment (GET /api/v2/observability/setup). acp sends it, with a gateway key, to each gateway controller that accepts it. Unset, the setup leaves it out and gateways keep their own settings. Needs otlp_endpoint and controller_url."},
}

// baseURL is the URL setting key holds, "" when it is unset, with no
// trailing slash. An error names the setting, never the URL.
func baseURL(config func(string) string, key string) (string, error) {
	raw := config(key)
	if raw == "" {
		return "", nil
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
	if key == "otlp_endpoint" && strings.HasSuffix(u.Path, "/v1/traces") {
		return "", errors.New("must be the base URL, without /v1/traces")
	}
	if key == "controller_url" && strings.HasSuffix(u.Path, "/api/v1") {
		return "", errors.New("must be the base URL, without /api/v1")
	}
	if key == "controller_url" && u.Scheme != "https" && !onThisMachine(u.Hostname()) {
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

// gatewayEndpoint is the gateway_otlp_endpoint setting, "" when unset: an
// http(s) URL with a host and a port from 1 to 65535, and nothing else. An
// error names the setting, never the URL.
func gatewayEndpoint(config func(string) string) (string, error) {
	const key = "gateway_otlp_endpoint"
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
// slash: an http(s) URL with a host and a port from 1 to 65535, and nothing
// else. The error says what is wrong, never the URL.
func checkGatewayURL(raw string) (string, error) {
	refused := errors.New("must be http(s)://<host>:<port>, with no path, login, query or fragment")
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Port() == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", refused
	}
	if port, err := strconv.Atoi(u.Port()); err != nil || port < 1 || port > 65535 {
		return "", refused
	}
	return u.String(), nil
}

// What GET /observability/setup says an organization uses.
const (
	setupNone   = "none"
	setupShared = "shared"
	setupOwn    = "own"
)

// AgentSetup is the plane an organization uses, and where its agents and
// gateways send traces and its traces are read: none, the shared plane, or
// a connected plane, its own.
type AgentSetup struct {
	Plane               string `json:"plane"`
	OTLPEndpoint        string `json:"otlpEndpoint,omitempty"`
	ControllerURL       string `json:"controllerUrl,omitempty"`
	GatewayOTLPEndpoint string `json:"gatewayOtlpEndpoint,omitempty"`
	// Connected says whether the shared plane is connected to acp; set for the shared plane only.
	Connected *bool `json:"connected,omitempty"`
}

// agentSetup is the shared plane from config: its addresses when otlp_endpoint
// and controller_url are set, or none when both are unset.
func agentSetup(config func(string) string) (AgentSetup, error) {
	otlp, err := baseURL(config, "otlp_endpoint")
	if err != nil {
		return AgentSetup{}, err
	}
	controller, err := baseURL(config, "controller_url")
	if err != nil {
		return AgentSetup{}, err
	}
	gateway, err := gatewayEndpoint(config)
	if err != nil {
		return AgentSetup{}, err
	}
	switch {
	case otlp == "" && controller == "" && gateway != "":
		return AgentSetup{}, fmt.Errorf("observability: %s is set with no shared plane: set %s and %s too, or unset it",
			envName("gateway_otlp_endpoint"), envName("otlp_endpoint"), envName("controller_url"))
	case otlp == "" && controller == "":
		return AgentSetup{Plane: setupNone}, nil
	case otlp == "" || controller == "":
		return AgentSetup{}, fmt.Errorf("observability: set both %s and %s for a shared plane, or neither for none",
			envName("otlp_endpoint"), envName("controller_url"))
	}
	return AgentSetup{Plane: setupShared, OTLPEndpoint: otlp, ControllerURL: controller, GatewayOTLPEndpoint: gateway}, nil
}

// observabilityControlRoutes mounts the module's routes for signed-in users.
func observabilityControlRoutes(rt modkit.Runtime, setup setupRoute, keys keyRequests) {
	// Any signed-in user of the organization, as the Set up agent drawer needs.
	rt.Handle(http.MethodGet, "/observability/setup", "", setup.getSetup)
	// A credential: the core's agent key permission, recorded before it runs.
	rt.Handle(http.MethodPost, "/observability/agents/{agentName}/span-key", permAgentTokenManage, keys.createSpanKey,
		modkit.Audit(auditSpanKeyCreate), modkit.AuditFailClosed())
}

// setupRoute serves GET /observability/setup: the plane that serves the caller's organization.
type setupRoute struct {
	shared AgentSetup
	db     func() *gorm.DB
	hub    *hub
	log    *slog.Logger
}

// getSetup serves GET /observability/setup: the caller's organization's connected plane's addresses, else the shared
// plane's, else none.
func (s setupRoute) getSetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	setup, err := s.of(ctx, modkit.OrgID(ctx))
	if err != nil {
		s.log.ErrorContext(ctx, "observability: reading the organization's plane failed", "org", modkit.OrgID(ctx), "error", err)
		writeError(w, http.StatusInternalServerError, "reading the organization's plane failed")
		return
	}
	writeJSON(w, http.StatusOK, setup)
}

// of is the setup of org: its plane and that plane's addresses.
func (s setupRoute) of(ctx context.Context, org string) (AgentSetup, error) {
	id, err := s.hub.planeFor(ctx, s.db(), org)
	switch {
	case err != nil:
		return AgentSetup{}, err
	case id == "":
		return AgentSetup{Plane: setupNone}, nil
	case id == obsproto.SharedPlane:
		setup := s.shared
		connected, err := seenConnected(ctx, s.db(), obsproto.SharedPlane, dbx.Now())
		if err != nil {
			return AgentSetup{}, fmt.Errorf("reading the shared plane's connection: %w", err)
		}
		setup.Connected = &connected
		return setup, nil
	}
	var row plane
	if err := s.db().WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		return AgentSetup{}, fmt.Errorf("reading the organization's plane: %w", err)
	}
	return AgentSetup{Plane: setupOwn, OTLPEndpoint: row.OTLPEndpoint, ControllerURL: row.ControllerURL, GatewayOTLPEndpoint: row.GatewayOTLPEndpoint}, nil
}

// writeJSON writes v with status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError writes the core's error body with status: msg and the status's code.
func writeError(w http.ResponseWriter, status int, msg string) {
	httpx.WriteErrorResponse(w, status, msg)
}
