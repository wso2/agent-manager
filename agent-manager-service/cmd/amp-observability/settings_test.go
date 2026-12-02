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

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/backends"
)

// docRow is a setting's row in the settings table of
// docs/amp-lite/observability.md.
func docRow(s backends.Setting) string {
	def := ""
	if s.Default != "" {
		def = "`" + s.Default + "`"
	}
	desc := strings.ReplaceAll(s.Description, "|", `\|`)
	if s.Secret {
		desc += " **Secret.**"
	}
	return fmt.Sprintf("| `%s` | `%s` | %s | %s |", s.Key, backends.EnvName(s.Key), def, desc)
}

// TestDocListsEverySetting: the data-plane settings table in
// docs/amp-lite/observability.md is the binary's list, row for row.
func TestDocListsEverySetting(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "amp-lite", "observability.md"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		switch {
		case line == "| Key | Environment | Default | Description |":
			in = true
		case in && strings.HasPrefix(line, "|---"):
		case in && strings.HasPrefix(line, "| `"):
			got = append(got, line)
		case in:
			in = false
		}
	}
	want := make([]string, 0, len(settings()))
	for _, s := range settings() {
		want = append(want, docRow(s))
	}
	if len(got) != len(want) {
		t.Errorf("the doc's table has %d rows, the binary %d settings", len(got), len(want))
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Errorf("row %d:\n doc:    %s\n binary: %s", i+1, got[i], want[i])
		}
	}
}
