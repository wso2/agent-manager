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

package store

// SourceGateway is AttrSpanSource on a span the gateway intake took.
const SourceGateway = "gateway"

// GatewaySpan is a gateway span's ID and parent, as the parent check reads them.
type GatewaySpan struct {
	SpanID       string
	ParentSpanID string
}

// KeptGatewaySpans is the parent check: the gateway spans whose parent is in
// traceSpans or is another kept gateway span.
func KeptGatewaySpans(traceSpans map[string]bool, gateway []GatewaySpan) map[string]bool {
	children := map[string][]string{}
	for _, g := range gateway {
		if g.ParentSpanID != "" {
			children[g.ParentSpanID] = append(children[g.ParentSpanID], g.SpanID)
		}
	}
	kept := map[string]bool{}
	var next []string
	for id, in := range traceSpans {
		if in {
			next = append(next, children[id]...)
		}
	}
	for len(next) > 0 {
		id := next[len(next)-1]
		next = next[:len(next)-1]
		if !kept[id] {
			kept[id] = true
			next = append(next, children[id]...)
		}
	}
	return kept
}
