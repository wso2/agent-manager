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

package modhost

import (
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// TestCheckManifestAuditDetails: an audit action's detail keys must name a
// kind the audit trail knows, since the kind decides how the value is
// redacted.
func TestCheckManifestAuditDetails(t *testing.T) {
	for name, tc := range map[string]struct {
		details map[string]string
		ok      bool
	}{
		"known kinds":   {details: map[string]string{"sourceUrl": "url", "count": "count"}, ok: true},
		"unknown kind":  {details: map[string]string{"token": "secret"}},
		"malformed key": {details: map[string]string{"Bad-Key": "name"}},
	} {
		t.Run(name, func(t *testing.T) {
			mf := modkit.Manifest{Name: "widgets", AuditActions: []modkit.AuditAction{{Name: "widget:update", Details: tc.details}}}
			if err := checkManifest(mf); (err == nil) != tc.ok {
				t.Errorf("checkManifest = %v, want ok %v", err, tc.ok)
			}
		})
	}
}

// TestCheckManifestAuditActionNames: a declared audit action is named like a
// permission, <action> or <resource>:<action> in snake_case, so it can be
// recorded under the module's namespace.
func TestCheckManifestAuditActionNames(t *testing.T) {
	for name, ok := range map[string]bool{
		"archive": true, "widget:archive": true, "widget:set_owner": true,
		"widgets.archive": false, "widget-archive": false, "widget:set-owner": false,
		"Widget:archive": false, "a:b:c": false,
	} {
		mf := modkit.Manifest{Name: "widgets", AuditActions: []modkit.AuditAction{{Name: name}}}
		if err := checkManifest(mf); (err == nil) != ok {
			t.Errorf("checkManifest(%q) = %v, want ok %v", name, err, ok)
		}
	}
}

// A managed kind is named <kind>/v<n>; anything else stops the server at boot.
func TestManifestManagedKinds(t *testing.T) {
	for kind, ok := range map[string]bool{
		"llm_provider/v1":          true,
		"llm_provider_template/v2": true,
		"llm_provider":             false,
		"LLMProvider/v1":           false,
		"llm_provider/1":           false,
		"":                         false,
	} {
		mf := modkit.Manifest{Name: "m", Manages: []string{kind}}
		if err := checkManifest(mf); (err == nil) != ok {
			t.Errorf("checkManifest(Manages: %q) = %v, want ok %v", kind, err, ok)
		}
	}
}
