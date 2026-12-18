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

package gwmcp

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// urlSecret is a credential that can sit in a URL.
const urlSecret = "sk-must-never-be-returned"

const internalDetail = "dial tcp 10.0.0.5:5432: password authentication failed"

// An internal failure is reported without its text, as REST answers 500; a refusal keeps its text.
func TestWrapToolErrorHidesInternalErrors(t *testing.T) {
	for _, err := range []error{
		errors.New(internalDetail),
		fmt.Errorf("saving the proxy: %w", errors.New(internalDetail)),
		fmt.Errorf("%w: %s", gwsvc.ErrAllGatewayDeploymentsFailed, internalDetail),
	} {
		got := wrapToolError("some_tool", err).Error()
		if strings.Contains(got, internalDetail) || !strings.HasPrefix(got, "some_tool: ") {
			t.Errorf("%v: got %q", err, got)
		}
	}
	if got := wrapToolError("some_tool", errors.New(internalDetail)).Error(); !strings.Contains(got, "internal error") {
		t.Errorf("got %q", got)
	}

	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: context must start with /", httpx.ErrInvalidInput), "context must start with /"},
		{fmt.Errorf("deploying: %w", gwerr.ErrContextInUse), gwerr.ErrContextInUse.Error()},
		{gwerr.ErrArtifactReadOnly, gwerr.ErrArtifactReadOnly.Error()},
		{&modkit.Error{Status: http.StatusConflict, Message: "refused by a hook"}, "refused by a hook"},
		{refuse(errors.New("display_name must not be empty")), "display_name must not be empty"},
	} {
		if got := wrapToolError("some_tool", tc.err).Error(); !strings.Contains(got, tc.want) {
			t.Errorf("%v: got %q, want it to contain %q", tc.err, got, tc.want)
		}
	}
}

func TestURLCredentialChecks(t *testing.T) {
	for raw, carries := range map[string]bool{
		"https://mcp.example.com/mcp":             false,
		"https://mcp.example.com/mcp?region=eu":   false,
		"https://user:pw@mcp.example.com/mcp":     true,
		"https://mcp.example.com/mcp?api_key=abc": true,
		"https://mcp.example.com/mcp?X-Token=abc": true,
		"https://mcp.example.com/mcp?sig=abc":     true,
		"https://mcp.example.com/mcp#access=abc":  true,
		"https://mcp.example.com/%zz":             true,
	} {
		if got := urlCarriesCredential(raw); got != carries {
			t.Errorf("urlCarriesCredential(%q) = %v, want %v", raw, got, carries)
		}
	}
	for raw, want := range map[string]string{
		"":                                      "",
		"https://mcp.example.com/mcp?region=eu": "https://mcp.example.com/mcp?region=eu",
		"https://u:" + urlSecret + "@mcp.example.com/mcp?token=" + urlSecret + "&region=eu#" + urlSecret: "https://mcp.example.com/mcp?region=eu",
		"https://mcp.example.com/%zz": "",
	} {
		if got := redactURL(raw); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestCreateMCPProxyRefusesCredentialInUpstreamURL(t *testing.T) {
	s, mock := setupTestServer(t)
	for _, url := range []string{
		"https://user:" + urlSecret + "@mcp.example.com/mcp",
		"https://mcp.example.com/mcp?api_key=" + urlSecret,
		"https://mcp.example.com/mcp#" + urlSecret,
	} {
		msg := mustFail(t, s, "create_mcp_proxy", map[string]any{"name": weatherProxyID, "display_name": "W", "version": "v1", "upstream_url": url})
		if !strings.Contains(msg, "must not carry a credential") {
			t.Errorf("%s: got %q", url, msg)
		}
		assertNoSecret(t, msg)
	}
	if n := len(mock.calls["CreateMCPProxy"]); n != 0 {
		t.Fatalf("a credential reached the service %d times", n)
	}
	mustCall(t, s, "create_mcp_proxy", map[string]any{
		"name": weatherProxyID, "display_name": "W", "version": "v1",
		"upstream_url": "https://mcp.example.com/mcp?region=eu",
	})
}

func TestMCPProxySummaryRedactsUpstreamURL(t *testing.T) {
	p := storedURLProxy(weatherProxyID)
	p.Upstream.URL = "https://u:" + urlSecret + "@weather.example.com/mcp?token=" + urlSecret
	got := toMCPProxySummary(p)
	if got.UpstreamURL != "https://weather.example.com/mcp" || !got.UpstreamAuthConfigured {
		t.Errorf("got %+v", got)
	}
}

// Every tool that changes state records an action the module declares, and no read tool records one.
func TestToolAuditActionsAreDeclared(t *testing.T) {
	session, _ := setupTestServer(t)
	declared := map[string]bool{}
	for _, a := range gwaudit.Actions {
		declared[a.Name] = true
	}
	for name, tool := range session.tools {
		action := tool.opts.AuditAction
		switch {
		case tool.tool.ReadOnly && action != "":
			t.Errorf("%s: a read records %q", name, action)
		case !tool.tool.ReadOnly && !declared[action]:
			t.Errorf("%s: audit action %q is not in gwaudit.Actions", name, action)
		}
	}
}

// A URL the SSRF guard refuses is a refusal the model can act on, as REST's 400 is, but its text is fixed: the cause
// can quote the URL and any credential in it.
func TestWrapToolErrorRefusesInvalidURLWithoutQuotingIt(t *testing.T) {
	cause := fmt.Errorf("%w: parse \"https://user:%s@10.0.0.5/%%zz\": invalid URL escape", ssrf.ErrInvalidURL, urlSecret)
	for _, err := range []error{wrapToolError("create_mcp_proxy", cause), wrapMCPProxyWriteError("create_mcp_proxy", cause)} {
		if !errors.Is(err, ssrf.ErrInvalidURL) {
			t.Errorf("%v does not wrap ssrf.ErrInvalidURL", err)
		}
		if strings.Contains(err.Error(), urlSecret) || strings.Contains(err.Error(), "10.0.0.5") {
			t.Errorf("the refusal quotes the URL: %v", err)
		}
		if strings.Contains(err.Error(), "internal error") {
			t.Errorf("the refusal reads as an internal error: %v", err)
		}
	}
}
