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
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gatewaytoken"
)

func gatewayConfig() *GatewayConfig {
	return &GatewayConfig{
		ControlPlaneHost: "amp-api:9243", AdminPassword: "pw", AMPJWKSURL: "http://amp-api:8080/jwks",
		ThunderIssuer: "http://thunder.amp.localhost:8080", ThunderJWKSURL: "http://thunder:8080/oauth2/jwks",
		Host: "default-default.gateway.localhost", ListenerPort: 19080,
	}
}

func TestWriteGatewayKeepsGeneratedMaterial(t *testing.T) {
	dir := t.TempDir()
	if err := WriteGateway(gatewayConfig(), dir); err != nil {
		t.Fatal(err)
	}
	token := readFile(t, filepath.Join(dir, RegistrationTokenFile))
	if _, err := gatewaytoken.Prefix(token); err != nil {
		t.Fatalf("generated token %q: %v", token, err)
	}
	key := readFile(t, filepath.Join(dir, gatewayAESKeyFile))
	cert := readFile(t, filepath.Join(dir, gatewayCertFile))
	if len(key) != 32 || !strings.Contains(cert, "BEGIN CERTIFICATE") {
		t.Fatalf("key length %d, cert %q", len(key), cert)
	}
	conf := readFile(t, filepath.Join(dir, GatewayConfigFile))
	for _, want := range []string{
		`token = "` + token + `"`, `host = "amp-api:9243"`, "listener_port = 19080", `gatewayhost = "default-default.gateway.localhost"`,
		"[tracing]\nenabled = false\n", "send_workload_token = false",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("config.toml lacks %q", want)
		}
	}
	if strings.Contains(conf, "auth_mode") {
		t.Error("config.toml sets an auth mode without a workload credential")
	}
	if readFile(t, filepath.Join(dir, RuntimeConfigFile)) != conf {
		t.Error("without a workload credential gateway-runtime.toml differs from config.toml")
	}

	if err := WriteGateway(gatewayConfig(), dir); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, RegistrationTokenFile)) != token ||
		readFile(t, filepath.Join(dir, gatewayAESKeyFile)) != key ||
		readFile(t, filepath.Join(dir, gatewayCertFile)) != cert {
		t.Error("a rerun replaced generated material")
	}

	configured, _ := gatewaytoken.New()
	cfg := gatewayConfig()
	cfg.RegistrationToken = configured
	if err := WriteGateway(cfg, dir); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, RegistrationTokenFile)) != configured ||
		!strings.Contains(readFile(t, filepath.Join(dir, GatewayConfigFile)), configured) {
		t.Error("a configured token did not replace the kept one")
	}
}

func TestLoadGatewayConfigRejectsMalformedToken(t *testing.T) {
	settings := map[string]string{
		"CONTROLPLANE_HOST": "amp-api:9243", "ADMIN_PASSWORD": "pw",
		"AMP_JWKS_URL": "http://a/jwks", "THUNDER_ISSUER": "http://t:8080",
		"THUNDER_JWKS_URL": "http://t/jwks", "HOST": "gw.localhost",
		"DEFAULT_GATEWAY_TOKEN": "too-short",
	}
	_, err := LoadGatewayConfig(func(k string) string { return settings[k] })
	if err == nil || !strings.Contains(err.Error(), "MODULE_AI_GATEWAY_DEFAULT_GATEWAY_TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

func TestWriteGatewayWithoutPlatformIdentityProvider(t *testing.T) {
	dir := t.TempDir()
	cfg := gatewayConfig()
	cfg.ThunderIssuer, cfg.ThunderJWKSURL = "", ""
	if err := WriteGateway(cfg, dir); err != nil {
		t.Fatal(err)
	}
	conf := readFile(t, filepath.Join(dir, GatewayConfigFile))
	if strings.Contains(conf, "ThunderKeyManager") {
		t.Error("config.toml seeds ThunderKeyManager with no issuer configured")
	}
	if !strings.Contains(conf, `name = "agent-manager-service"`) {
		t.Error("config.toml lacks the agent-manager-service key manager")
	}

	if err := WriteGateway(gatewayConfig(), dir); err != nil {
		t.Fatal(err)
	}
	conf = readFile(t, filepath.Join(dir, GatewayConfigFile))
	for _, want := range []string{`name = "ThunderKeyManager"`, `issuer = "http://thunder.amp.localhost:8080"`, `uri = "http://thunder:8080/oauth2/jwks"`} {
		if !strings.Contains(conf, want) {
			t.Errorf("config.toml lacks %q", want)
		}
	}
}

func TestLoadGatewayConfigPlatformIdentityProvider(t *testing.T) {
	base := map[string]string{
		"CONTROLPLANE_HOST": "amp-api:9243", "ADMIN_PASSWORD": "pw",
		"AMP_JWKS_URL": "http://a/jwks", "HOST": "gw.localhost",
	}
	load := func(extra map[string]string) (*GatewayConfig, error) {
		return LoadGatewayConfig(func(k string) string {
			if v, ok := extra[k]; ok {
				return v
			}
			return base[k]
		})
	}
	if cfg, err := load(nil); err != nil || cfg.ThunderIssuer != "" {
		t.Fatalf("without an identity provider: cfg = %+v, err = %v", cfg, err)
	}
	for _, only := range []string{"THUNDER_ISSUER", "THUNDER_JWKS_URL"} {
		_, err := load(map[string]string{only: "http://t"})
		if err == nil || !strings.Contains(err.Error(), "must be set together") {
			t.Errorf("only %s set: err = %v", only, err)
		}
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

// The controller's workload credential is created once in its own directory, readable by its owner only,
// and its id and secret hash, never the secret, go in the gateway directory.
func TestWriteGatewayWorkloadCredential(t *testing.T) {
	dir, credDir := t.TempDir(), filepath.Join(t.TempDir(), "credential")
	cfg := gatewayConfig()
	cfg.CredentialDir = credDir
	if err := WriteGateway(cfg, dir); err != nil {
		t.Fatal(err)
	}
	credPath := filepath.Join(credDir, WorkloadCredentialFile)
	cred := readFile(t, credPath)
	id, secret, ok := strings.Cut(cred, ".")
	if _, err := uuid.Parse(id); !ok || err != nil || len(secret) != 43 {
		t.Fatalf("workload credential %q is not <uuid>.<43 base64url characters>", cred)
	}
	if info, err := os.Stat(credPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("workload credential mode: %v, %v", info, err)
	}
	sum := sha256.Sum256([]byte(secret))
	record := readFile(t, filepath.Join(dir, WorkloadCredentialHashFile))
	if record != id+" "+hex.EncodeToString(sum[:])+"\n" {
		t.Errorf("credential record %q, want its id and the secret's SHA-256", record)
	}
	for _, name := range []string{GatewayConfigFile, RegistrationTokenFile, WorkloadCredentialHashFile} {
		if strings.Contains(readFile(t, filepath.Join(dir, name)), secret) {
			t.Errorf("%s holds the credential's secret", name)
		}
	}

	if err := WriteGateway(cfg, dir); err != nil {
		t.Fatal(err)
	}
	if readFile(t, credPath) != cred || readFile(t, filepath.Join(dir, WorkloadCredentialHashFile)) != record {
		t.Error("a rerun replaced the workload credential")
	}

	plain := t.TempDir()
	if err := WriteGateway(gatewayConfig(), plain); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(plain, WorkloadCredentialHashFile)); !os.IsNotExist(err) {
		t.Errorf("without a credential directory no credential is written: %v", err)
	}
}

// With a workload credential the controller connects in workload mode without the registration token, and
// gateway-runtime's file differs from the controller's only in turning tracing on.
func TestWriteGatewayWorkloadModeTracesInRuntimeOnly(t *testing.T) {
	dir := t.TempDir()
	cfg := gatewayConfig()
	cfg.CredentialDir = filepath.Join(t.TempDir(), "credential")
	if err := WriteGateway(cfg, dir); err != nil {
		t.Fatal(err)
	}
	conf := readFile(t, filepath.Join(dir, GatewayConfigFile))
	for _, want := range []string{
		"[controller.controlplane]\n", "auth_mode = \"workload\"\nhost = \"\"\ntoken = \"\"\n",
		`heartbeat_url = "https://amp-api:9243/api/internal/v1/workloads/heartbeat"`,
		`credential_file = "/amp/gw-credential/workload-credential"`,
		"[tracing]\nenabled = false\n", `endpoint = "otel-collector:4319"`, "insecure = true\nsampling_rate = 1.0\n",
		`span_annotations = ["agent-manager/project-uid", "agent-manager/agent-uid", "agent-manager/environment-uid"]`,
		"send_workload_token = true",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("config.toml lacks %q", want)
		}
	}
	if token := readFile(t, filepath.Join(dir, RegistrationTokenFile)); strings.Contains(conf, token) {
		t.Error("config.toml holds the registration token in workload mode")
	}

	runtimePath := filepath.Join(dir, RuntimeConfigFile)
	want := strings.Replace(conf, "[tracing]\nenabled = false\n", "[tracing]\nenabled = true\n", 1)
	if got := readFile(t, runtimePath); got != want {
		t.Error("gateway-runtime.toml is not config.toml with tracing on")
	}
	if info, err := os.Stat(runtimePath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("gateway-runtime.toml mode: %v, %v", info, err)
	}
}
