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

package llmprovider

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// accessControlMode digs out accessControl.mode from a captured create body.
func accessControlMode(t *testing.T, raw []byte) (string, bool) {
	t.Helper()
	ac, ok := specOf(t, raw)["accessControl"].(map[string]any)
	if !ok {
		return "", false
	}
	mode, ok := ac["mode"].(string)
	return mode, ok
}

// A deployed proxy defaults to deny_all server-side, so a create that omits the
// access control block yields a provider that is configured correctly and still
// unreachable.
func TestCreate_SendsAllowAllAccessControlByDefault(t *testing.T) {
	ios, _, _ := newTestIO(true)
	clientFn, captured, closeFn := newTestClient(t, http.StatusCreated, sampleProviderResponse())
	defer closeFn()

	err := runCreate(context.Background(), &CreateOptions{
		IO: ios, ProviderClient: clientFn, Scope: baseScope(),
		ID: "openai", DisplayName: "OpenAI", Version: defaultVersion, Context: "/",
		Template: "openai", AuthType: "api-key",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	mode, ok := accessControlMode(t, captured.body)
	if !ok {
		t.Fatalf("no accessControl block in body=%s", captured.body)
	}
	if mode != "allow_all" {
		t.Errorf("accessControl.mode = %q, want allow_all", mode)
	}
}

func TestCreate_HonoursExplicitAccessMode(t *testing.T) {
	ios, _, _ := newTestIO(true)
	clientFn, captured, closeFn := newTestClient(t, http.StatusCreated, sampleProviderResponse())
	defer closeFn()

	err := runCreate(context.Background(), &CreateOptions{
		IO: ios, ProviderClient: clientFn, Scope: baseScope(),
		ID: "openai", DisplayName: "OpenAI", Version: defaultVersion, Context: "/",
		Template: "openai", AuthType: "api-key", AccessMode: "deny_all",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	mode, _ := accessControlMode(t, captured.body)
	if mode != "deny_all" {
		t.Errorf("accessControl.mode = %q, want deny_all", mode)
	}
}

// The spec pins version to ^v\d+\.\d+$. The old default "v1" cannot satisfy it and
// was accepted only because the server did not validate the pattern.
func TestDefaultVersionMatchesTheSpecPattern(t *testing.T) {
	if !versionRegex.MatchString(defaultVersion) {
		t.Errorf("defaultVersion %q does not match %s", defaultVersion, versionRegex)
	}
}

func TestGatewayHandles_TrimsAndDropsRepeats(t *testing.T) {
	got := gatewayHandles([]string{"edge", " edge ", "", "core", "edge"})
	want := []string{"edge", "core"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("gatewayHandles = %v, want %v", got, want)
	}
}

// --gateways goes into spec.gateways as handles: the server resolves them, so the CLI makes no gateway lookup.
func TestCreate_SendsGatewayHandles(t *testing.T) {
	ios, _, _ := newTestIO(true)
	clientFn, captured, closeFn := newTestClient(t, http.StatusCreated, sampleProviderResponse())
	defer closeFn()

	err := runCreate(context.Background(), &CreateOptions{
		IO: ios, ProviderClient: clientFn, Scope: baseScope(),
		ID: "openai", DisplayName: "OpenAI", Version: defaultVersion, Context: "/",
		Template: "openai", AuthType: "api-key", Gateways: []string{"edge", " core ", "edge"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	gateways, ok := specOf(t, captured.body)["gateways"].([]any)
	if !ok {
		t.Fatalf("no spec.gateways in body=%s", captured.body)
	}
	if len(gateways) != 2 || gateways[0] != "edge" || gateways[1] != "core" {
		t.Errorf("spec.gateways = %v, want [edge core]", gateways)
	}
}
