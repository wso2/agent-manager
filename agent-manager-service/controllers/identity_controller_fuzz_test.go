// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package controllers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
)

// requireHeldScopes passes exactly when every granted scope is held.
func FuzzRequireHeldScopes(f *testing.F) {
	f.Add("amp:role:update amp:org:view", "amp:org:view")
	f.Add("amp:org:view", "amp:org:view amp:role:delete")
	f.Add("amp:org:view", "amp:org:view ")
	f.Add("", "")
	f.Fuzz(func(t *testing.T, held, granted string) {
		grant := thundersvc.RolePermissionRequest{ResourceServerID: "rs", Permissions: strings.Split(granted, " ")}
		ctx := audit.WithRecorder(jwtassertion.ContextWithScopes(context.Background(), held), audit.NewNoopRecorder())
		w := httptest.NewRecorder()

		ok := requireHeldScopes(w, ctx, "ou-1", "fuzz", []thundersvc.RolePermissionRequest{grant})

		heldSet := map[string]bool{}
		for _, s := range strings.Fields(held) {
			heldSet[s] = true
		}
		want := true
		for _, s := range grant.Permissions {
			if !heldSet[s] {
				want = false
			}
		}
		if ok != want {
			t.Fatalf("held %q, granted %q: allowed = %v, want %v", held, granted, ok, want)
		}
		if !ok && w.Code != http.StatusForbidden {
			t.Fatalf("refusal wrote status %d, want 403", w.Code)
		}
	})
}
