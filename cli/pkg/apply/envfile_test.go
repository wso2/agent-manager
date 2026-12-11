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

package apply

import (
	"os"
	"path/filepath"
	"testing"
)

func writeEnv(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEnvFileEnvironmentWins(t *testing.T) {
	p := writeEnv(t, "KEY=b\nNAME=c\n")
	env := func(n string) (string, bool) {
		if n == "KEY" {
			return "a", true
		}
		return "", false
	}
	l, err := LoadEnvFile(p, env)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := l("KEY"); v != "a" {
		t.Fatalf("KEY = %q, want a", v)
	}
	if v, ok := l("NAME"); !ok || v != "c" {
		t.Fatalf("NAME = %q, %v, want c", v, ok)
	}
	if _, ok := l("NOPE"); ok {
		t.Fatal("NOPE should be unset")
	}
}

func TestEnvFileSyntax(t *testing.T) {
	p := writeEnv(t, "# comment\n\nexport A=1\nB='x y'\nC=\"q\"\n")
	l, err := LoadEnvFile(p, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"A": "1", "B": "x y", "C": "q"} {
		if v, ok := l(k); !ok || v != want {
			t.Errorf("%s = %q, %v, want %q", k, v, ok, want)
		}
	}
}

func TestEnvFileMissing(t *testing.T) {
	if _, err := LoadEnvFile(filepath.Join(t.TempDir(), "nope"), nil); err == nil {
		t.Fatal("expected error")
	}
}
