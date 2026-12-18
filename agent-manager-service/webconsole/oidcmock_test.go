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

package webconsole

import (
	"encoding/json"
	"flag"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/all"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

var update = flag.Bool("update", false, "rewrite .github/compose/oidc/config.json's scopes from Scopes()")

const oidcMockConfig = "../../.github/compose/oidc/config.json"

// consoleScopes is what Scopes() gives in the amp binary, whose module host
// registers every compiled-in module's permissions: the OIDC basics, the
// core's scopes and each module's, on or off.
func consoleScopes() []string {
	scopes := []string{"openid", "profile", "email"}
	for _, p := range rbac.CorePermissions {
		scopes = append(scopes, p.Scope())
	}
	for _, m := range modkit.Registered() {
		mf := m.Manifest()
		for _, p := range mf.Permissions {
			scopes = append(scopes, rbac.Permission(mf.PermissionName(p.Name)).Scope())
		}
	}
	slices.Sort(scopes)
	return slices.Compact(scopes)
}

// The mock OIDC provider CI signs the console in through grants every scope
// the console requests, so the UI journeys see every page. Its config lists
// them, as the mock does not keep an authorize request's scope for the token.
func TestOIDCMockGrantsEveryConsoleScope(t *testing.T) {
	raw, err := os.ReadFile(oidcMockConfig)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	want := consoleScopes()
	mappings := 0
	for _, cb := range cfg["tokenCallbacks"].([]any) {
		for _, m := range cb.(map[string]any)["requestMappings"].([]any) {
			claims := m.(map[string]any)["claims"].(map[string]any)
			mappings++
			if *update {
				claims["scope"] = strings.Join(want, " ")
				continue
			}
			got := strings.Fields(claims["scope"].(string))
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("%s lists other scopes than the console requests; run: "+
					"go test ./webconsole -run TestOIDCMockGrantsEveryConsoleScope -update", oidcMockConfig)
			}
		}
	}
	if mappings == 0 {
		t.Fatalf("%s has no request mappings", oidcMockConfig)
	}
	if *update {
		out, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(oidcMockConfig, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
