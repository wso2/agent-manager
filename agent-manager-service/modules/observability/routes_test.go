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
	"strings"
	"testing"
)

func TestAgentSetupReadsBothURLs(t *testing.T) {
	got, err := agentSetup(func(string) string { return "" })
	if err != nil || got != (AgentSetup{OTLPEndpoint: defaultOTLPEndpoint, QueryURL: defaultQueryURL}) {
		t.Errorf("defaults = %+v, %v", got, err)
	}
	set := map[string]string{"otlp-endpoint": "https://otel.example.com/", "query-url": "https://traces.example.com:8443/q/"}
	got, err = agentSetup(func(k string) string { return set[k] })
	if err != nil || got != (AgentSetup{OTLPEndpoint: "https://otel.example.com", QueryURL: "https://traces.example.com:8443/q"}) {
		t.Errorf("set = %+v, %v; want them with no trailing slash", got, err)
	}
}

func TestBaseURLRefusals(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"query-url", "traces.example.com"},
		{"query-url", "ftp://traces.example.com"},
		{"query-url", "https://user:s3cret@traces.example.com"},
		{"query-url", "https://traces.example.com/?token=s3cret"},
		{"query-url", "https://traces.example.com/#s3cret"},
		{"otlp-endpoint", "http://localhost:4318/v1/traces"},
	} {
		_, err := baseURL(func(string) string { return tc.value }, tc.key, "")
		if err == nil || !strings.Contains(err.Error(), envName(tc.key)) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s=%q: %v, want a refusal naming the setting and not the URL", tc.key, tc.value, err)
		}
	}
}
