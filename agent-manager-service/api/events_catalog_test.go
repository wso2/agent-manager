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

package api

import (
	"regexp"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub"
)

// Every operation the spec declares an event on must be a real, registered
// route, the core's or a module's, or its event would silently never fire
// after a route is renamed. Path parameter names may differ from the spec's.
func TestEventCatalogRoutesAreRegistered(t *testing.T) {
	unnamed := regexp.MustCompile(`\{[^}]*\}`)
	registered := map[string]bool{}
	_, gateway, _ := mountedGateway(t)
	_, hub, _ := mountedModule(t, aihub.Module())
	for _, meta := range append(append(registerAllRoutesForAudit(t).Routes(), gateway...), hub...) {
		registered[unnamed.ReplaceAllString(meta.Pattern, "{}")] = true
	}
	for _, pattern := range events.RoutePatterns() {
		if pendingModelEventRoutes[pattern] { // [model-split]
			continue
		}
		if !registered[pattern] {
			t.Errorf("the spec declares an event on %q, which is not a registered route", pattern)
		}
		name, _, _ := events.RouteEventType(pattern)
		if _, ok := events.Lookup(name); !ok {
			t.Errorf("route %q emits %q, which is not in the event catalog", pattern, name)
		}
	}
}
