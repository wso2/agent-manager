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

package aigateway

import "testing"

// The console turns on only the pages the server lists, so a page left out shows as "not available" even with the
// module on and the user allowed. The Model catalog is listed to anyone who can read Models.
func TestUIListsTheModelCatalog(t *testing.T) {
	for _, p := range ui.Pages {
		if p.ID == "ai-gateway/models" {
			if p.Permission != "model:read" {
				t.Fatalf("ai-gateway/models is gated on %q, want model:read", p.Permission)
			}
			return
		}
	}
	t.Fatal("ai-gateway/models is not in the module's UI pages, so the console hides the Model catalog")
}
