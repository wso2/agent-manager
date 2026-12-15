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

package gwinit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gatewaytoken"
)

func TestWriteGatewayKeepsGeneratedToken(t *testing.T) {
	dir := t.TempDir()
	if err := WriteGateway(&GatewayConfig{}, dir); err != nil {
		t.Fatal(err)
	}
	token := readFile(t, filepath.Join(dir, RegistrationTokenFile))
	if _, err := gatewaytoken.Prefix(token); err != nil {
		t.Fatalf("generated token %q: %v", token, err)
	}

	if err := WriteGateway(&GatewayConfig{}, dir); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, RegistrationTokenFile)) != token {
		t.Error("a rerun replaced the generated token")
	}

	for _, sub := range []string{KeysDir, SpanKeyDir} {
		if fi, err := os.Stat(filepath.Join(dir, sub)); err != nil || !fi.IsDir() {
			t.Errorf("key folder %s: %v", sub, err)
		}
	}

	configured, _ := gatewaytoken.New()
	if err := WriteGateway(&GatewayConfig{RegistrationToken: configured}, dir); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, RegistrationTokenFile)) != configured {
		t.Error("a configured token did not replace the kept one")
	}
}

// TestWriteGatewayLeavesAKeysFileNoGatewayKeyMatches: the collector can read
// the gateways' keys file before amp-api writes it, and a rerun keeps
// amp-api's file.
func TestWriteGatewayLeavesAKeysFileNoGatewayKeyMatches(t *testing.T) {
	dir := t.TempDir()
	if err := WriteGateway(&GatewayConfig{}, dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, KeysDir, KeysFile)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, want 0644 so the collector reads it", fi.Mode().Perm())
	}
	var set struct {
		Keys []struct{ Kty, Kid, Alg, N, E string } `json:"keys"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &set); err != nil {
		t.Fatal(err)
	}
	if len(set.Keys) != 1 || set.Keys[0].Kty != "RSA" || set.Keys[0].Alg != "RS256" || set.Keys[0].N == "" ||
		!strings.HasPrefix(set.Keys[0].Kid, "none-") {
		t.Errorf("keys = %+v, want one RSA key nothing signs for", set.Keys)
	}

	const written = `{"keys":[]}` + "\n"
	if err := os.WriteFile(path, []byte(written), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteGateway(&GatewayConfig{}, dir); err != nil {
		t.Fatal(err)
	}
	if readFile(t, path) != written {
		t.Error("a rerun replaced amp-api's keys file")
	}
}

// TestWriteGatewayKeepsTheKeyFolderFromOthers: only amp-api and its group
// reach the bundled gateway's key; the public keys folder stays open.
func TestWriteGatewayKeepsTheKeyFolderFromOthers(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, SpanKeyDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteGateway(&GatewayConfig{}, dir); err != nil {
		t.Fatal(err)
	}
	for sub, want := range map[string]os.FileMode{SpanKeyDir: 0o750, KeysDir: 0o755} {
		fi, err := os.Stat(filepath.Join(dir, sub))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s mode = %v, want %v", sub, fi.Mode().Perm(), want)
		}
	}
}

func TestLoadGatewayConfigRejectsMalformedToken(t *testing.T) {
	_, err := LoadGatewayConfig(func(k string) string {
		if k == "DEFAULT_GATEWAY_TOKEN" {
			return "too-short"
		}
		return ""
	})
	if err == nil || !strings.Contains(err.Error(), "MODULE_AI_GATEWAY_DEFAULT_GATEWAY_TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
