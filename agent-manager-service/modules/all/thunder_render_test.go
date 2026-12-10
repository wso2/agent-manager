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

package all_test

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/ampinit"
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/all"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// The modules amp ships must render into a resource server ThunderID's
// importer accepts: no resource handle twice, and every permission a module
// declares issued as amp:<namespace>:<resource>:<action>.
func TestRenderThunderWithTheShippedModules(t *testing.T) {
	for k, v := range map[string]string{
		"THUNDER_BASE_URL":          "https://id.example.com",
		"SERVER_PUBLIC_URL":         "https://api.example.com/",
		"IDP_CLIENT_SECRET":         "s1",
		"AMP_CONSOLE_CLIENT_SECRET": "s2",
		"THUNDER_CLIENT_SECRET":     "s4",
	} {
		t.Setenv(k, v)
	}
	cfg, err := ampinit.LoadThunderConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Modules) == 0 {
		t.Fatal("no modules are linked")
	}
	files, err := ampinit.RenderThunder(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var app struct {
		InboundAuthConfig []struct {
			Config struct {
				Scopes []string `yaml:"scopes"`
			} `yaml:"config"`
		} `yaml:"inboundAuthConfig"`
	}
	if err := yaml.Unmarshal(files["bootstrap/50-amp-api-client.yaml"], &app); err != nil {
		t.Fatal(err)
	}
	scopes := app.InboundAuthConfig[0].Config.Scopes
	for _, mf := range cfg.Modules {
		for _, p := range mf.Permissions {
			scope := rbac.Permission(mf.PermissionName(p.Name)).Scope()
			if !slices.Contains(scopes, scope) {
				t.Errorf("the API client cannot request %s", scope)
			}
			if strings.ContainsAny(scope, "-.") {
				t.Errorf("scope %s is not snake_case and colon-delimited", scope)
			}
		}
	}
}
