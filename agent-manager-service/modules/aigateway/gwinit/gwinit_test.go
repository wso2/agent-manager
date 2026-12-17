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

	if fi, err := os.Stat(filepath.Join(dir, SpanKeyDir)); err != nil || !fi.IsDir() {
		t.Errorf("key folder: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("wrote %d files, want only the token and the key folder", len(entries))
	}

	configured, _ := gatewaytoken.New()
	if err := WriteGateway(&GatewayConfig{RegistrationToken: configured}, dir); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, RegistrationTokenFile)) != configured {
		t.Error("a configured token did not replace the kept one")
	}
}

// TestWriteGatewayKeepsTheKeyFolderFromOthers: only amp-api and its group
// reach the bundled gateway's key.
func TestWriteGatewayKeepsTheKeyFolderFromOthers(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, SpanKeyDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteGateway(&GatewayConfig{}, dir); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, SpanKeyDir))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o750 {
		t.Errorf("mode = %v, want 0750", fi.Mode().Perm())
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
