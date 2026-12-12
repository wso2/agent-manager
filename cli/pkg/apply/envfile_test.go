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
	"strings"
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
	p := writeEnv(t, "CHOREO_AM_KEY=b\nCHOREO_AM_NAME=c\n")
	env := func(n string) (string, bool) {
		if n == "CHOREO_AM_KEY" {
			return "a", true
		}
		return "", false
	}
	l, err := LoadEnvFiles([]string{p}, env)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := l("CHOREO_AM_KEY"); v != "a" {
		t.Fatalf("KEY = %q, want a", v)
	}
	if v, ok := l("CHOREO_AM_NAME"); !ok || v != "c" {
		t.Fatalf("NAME = %q, %v, want c", v, ok)
	}
	if _, ok := l("CHOREO_AM_NOPE"); ok {
		t.Fatal("NOPE should be unset")
	}
}

func TestEnvFileSyntax(t *testing.T) {
	p := writeEnv(t, "# comment\n\nexport CHOREO_AM_A=1\nCHOREO_AM_B='x y'\nCHOREO_AM_C=\"q\"\n")
	l, err := LoadEnvFiles([]string{p}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"CHOREO_AM_A": "1", "CHOREO_AM_B": "x y", "CHOREO_AM_C": "q"} {
		if v, ok := l(k); !ok || v != want {
			t.Errorf("%s = %q, %v, want %q", k, v, ok, want)
		}
	}
}

func TestEnvFileMissing(t *testing.T) {
	if _, err := LoadEnvFiles([]string{filepath.Join(t.TempDir(), "nope")}, nil); err == nil {
		t.Fatal("expected error")
	}
}

func noEnv(string) (string, bool) { return "", false }

func TestEnvFileInlineComments(t *testing.T) {
	p := writeEnv(t, "CHOREO_AM_A=sk-abc  # prod key\n"+
		"CHOREO_AM_B=abc#def\n"+
		"CHOREO_AM_C=\"x # y\"\n"+
		"CHOREO_AM_D='x # y' # note\n"+
		"CHOREO_AM_E=v\t# tab comment\n")
	l, err := LoadEnvFiles([]string{p}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"CHOREO_AM_A": "sk-abc", "CHOREO_AM_B": "abc#def", "CHOREO_AM_C": "x # y",
		"CHOREO_AM_D": "x # y", "CHOREO_AM_E": "v",
	} {
		if v, ok := l(k); !ok || v != want {
			t.Errorf("%s = %q, %v, want %q", k, v, ok, want)
		}
	}
}

// The file may hold the agent's own variables, in any shape: only
// CHOREO_AM_ lines are parsed, so another variable's multi-line PEM or
// stray text never fails the run.
func TestEnvFileIgnoresOtherLines(t *testing.T) {
	p := writeEnv(t, "TLS_KEY=\"-----BEGIN PRIVATE KEY-----\n"+
		"MIIBVQIBADANBgkqhkiG9w0BAQEFAASCAT8wggE7AgEAAkEA==\n"+
		"-----END PRIVATE KEY-----\"\n"+
		"just some junk\n"+
		"export OTHER thing\n"+
		"CHOREO_AM_KEY=sk\n")
	l, err := LoadEnvFiles([]string{p}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := l("CHOREO_AM_KEY"); !ok || v != "sk" {
		t.Fatalf("CHOREO_AM_KEY = %q, %v", v, ok)
	}
	if _, ok := l("TLS_KEY"); ok {
		t.Fatal("TLS_KEY should not be read")
	}
}

func TestEnvFileMalformedChoreoLine(t *testing.T) {
	for _, line := range []string{"CHOREO_AM_KEY\n", "export CHOREO_AM_KEY\n", "CHOREO_AM_X Y=1\n", "CHOREO_AM_PEM=\"-----BEGIN\n"} {
		p := writeEnv(t, "OK=1\n"+line)
		_, err := LoadEnvFiles([]string{p}, noEnv)
		if err == nil || !strings.Contains(err.Error(), p+":2") {
			t.Errorf("%q: err = %v, want %s:2", line, err, p)
		}
	}
}

func TestEnvFilesMerged(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.env"), filepath.Join(dir, "b.env")
	if err := os.WriteFile(a, []byte("CHOREO_AM_A=1\nCHOREO_AM_SAME=s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("CHOREO_AM_B=2\nCHOREO_AM_SAME=s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := func(n string) (string, bool) {
		if n == "CHOREO_AM_B" {
			return "shell", true
		}
		return "", false
	}
	l, err := LoadEnvFiles([]string{a, b}, env)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"CHOREO_AM_A": "1", "CHOREO_AM_B": "shell", "CHOREO_AM_SAME": "s"} {
		if v, ok := l(k); !ok || v != want {
			t.Errorf("%s = %q, %v, want %q", k, v, ok, want)
		}
	}
}

func TestEnvFilesConflict(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.env"), filepath.Join(dir, "b.env")
	if err := os.WriteFile(a, []byte("CHOREO_AM_KEY=first-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("CHOREO_AM_KEY=second-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadEnvFiles([]string{a, b}, noEnv)
	if err == nil {
		t.Fatal("expected a conflict error")
	}
	msg := err.Error()
	for _, want := range []string{"CHOREO_AM_KEY", a, b} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q lacks %q", msg, want)
		}
	}
	for _, secret := range []string{"first-secret", "second-secret"} {
		if strings.Contains(msg, secret) {
			t.Errorf("error %q leaks a value", msg)
		}
	}
}

// A name repeated within one file takes its last value, as with source; only
// differing final values across files conflict.
func TestEnvFileRepeatedNameLastWins(t *testing.T) {
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "a.env"), filepath.Join(dir, "b.env"), filepath.Join(dir, "c.env")
	if err := os.WriteFile(a, []byte("CHOREO_AM_KEY=first\nCHOREO_AM_KEY=second\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("CHOREO_AM_KEY=second\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c, []byte("CHOREO_AM_KEY=first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := LoadEnvFiles([]string{a}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := l("CHOREO_AM_KEY"); v != "second" {
		t.Errorf("CHOREO_AM_KEY = %q, want second", v)
	}
	if _, err := LoadEnvFiles([]string{a, b}, noEnv); err != nil {
		t.Errorf("same final value in two files: %v", err)
	}
	if _, err := LoadEnvFiles([]string{a, c}, noEnv); err == nil {
		t.Error("expected a conflict between a's final value and c")
	}
}
