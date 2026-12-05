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
	"maps"
	"slices"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// TestWorkloads: observability-query is the only workload, so the only
// holder of keys.read; it is required and holds only the scopes of its own
// calls, never traces.read, and is told each of its endpoints.
func TestWorkloads(t *testing.T) {
	ws := (module{}).Manifest().Workloads
	if len(ws) != 1 || ws[0].Name != QueryWorkload || !ws[0].Required {
		t.Fatalf("workloads = %+v, want only observability-query, required", ws)
	}
	if !slices.Equal(ws[0].Scopes, []string{obsproto.ScopeTracesDelete, obsproto.ScopeHealthReport, obsproto.ScopeKeysRead}) {
		t.Errorf("observability-query's scopes = %v", ws[0].Scopes)
	}
	endpoints := map[string]string{}
	for _, e := range ws[0].Endpoints {
		endpoints[e.Name] = e.Path
	}
	want := map[string]string{
		obsproto.EndpointLease: obsproto.PathLease, obsproto.EndpointDone: obsproto.PathDone,
		obsproto.EndpointReport: obsproto.PathReport, obsproto.EndpointKeys: obsproto.PathKeys,
	}
	if !maps.Equal(endpoints, want) {
		t.Errorf("observability-query's endpoints = %v, want %v", endpoints, want)
	}
	if !slices.Equal(ws[0].Protocols, []string{obsproto.Protocol}) {
		t.Errorf("observability-query speaks %v", ws[0].Protocols)
	}
}
