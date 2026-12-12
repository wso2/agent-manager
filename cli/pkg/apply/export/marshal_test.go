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

package export

import (
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
)

func TestMarshalPutsTopKeysFirstAndJoinsDocuments(t *testing.T) {
	docs := []Doc{
		{"zeta": 1, "spec": map[string]any{"b": 1, "a": 2}, "metadata": map[string]any{"name": "x"}, "kind": "A", "apiVersion": apply.APIVersion},
		{"spec": map[string]any{}, "kind": "B", "apiVersion": apply.APIVersion, "metadata": map[string]any{"name": "y"}},
	}
	b, err := Marshal(docs)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(string(b), "---\n")
	if len(parts) != 2 {
		t.Fatalf("parts = %d:\n%s", len(parts), b)
	}
	var keys []string
	for _, l := range strings.Split(parts[0], "\n") {
		if l != "" && l[0] != ' ' {
			keys = append(keys, strings.TrimSuffix(strings.SplitN(l, ":", 2)[0], ":"))
		}
	}
	if got := strings.Join(keys, ","); got != "apiVersion,kind,metadata,spec,zeta" {
		t.Errorf("order = %s", got)
	}
	if !strings.Contains(parts[0], "  a: 2\n  b: 1\n") {
		t.Errorf("nested keys not sorted:\n%s", parts[0])
	}
}
