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
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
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
		"[controller.policy_server.tls]\nenabled = false\n", "[policy_engine.xds.tls]\nenabled = false\n",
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
	cfg.CredentialDir, cfg.RuntimeKeyDir = credDir, filepath.Join(t.TempDir(), "runtime-key")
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
	cfg.CredentialDir, cfg.RuntimeKeyDir = filepath.Join(t.TempDir(), "credential"), filepath.Join(t.TempDir(), "runtime-key")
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
		"[controller.policy_server.tls]\n# Mutual TLS", "enabled = true\n" +
			`cert_file = "/amp/gw/policy-xds/server.crt"` + "\n" +
			`key_file = "/amp/gw-credential/policy-xds-server.key"` + "\n" +
			`client_ca_file = "/amp/gw/policy-xds/ca.crt"` + "\n" +
			`allowed_client_identities = ["spiffe://amp/gateway-runtime/policy-engine"]` + "\n",
		"[policy_engine.xds.tls]\nenabled = true\n" +
			`cert_path = "/amp/gw/policy-xds/client.crt"` + "\n" +
			`key_path = "/amp/gw-runtime-key/policy-xds-client.key"` + "\n" +
			`ca_path = "/amp/gw/policy-xds/ca.crt"` + "\n",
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

// The policy xDS link's CA signs a server certificate for gateway-controller and a client certificate for
// the policy engine's identity; the CA key is never written, each key sits only in its owner's directory,
// and the files are kept on a rerun and all replaced when one is missing.
func TestWriteGatewayPolicyXDSCertificates(t *testing.T) {
	dir, credDir, keyDir := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := gatewayConfig()
	cfg.CredentialDir, cfg.RuntimeKeyDir = credDir, keyDir
	if err := WriteGateway(cfg, dir); err != nil {
		t.Fatal(err)
	}
	ca := parseCert(t, readFile(t, filepath.Join(dir, PolicyXDSCAFile)))
	if !ca.IsCA {
		t.Fatal("the policy xDS CA certificate is not a CA")
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	serverPEM, serverKey := readFile(t, filepath.Join(dir, PolicyXDSServerCertFile)), readFile(t, filepath.Join(credDir, PolicyXDSServerKeyFile))
	clientPEM, clientKey := readFile(t, filepath.Join(dir, PolicyXDSClientCertFile)), readFile(t, filepath.Join(keyDir, PolicyXDSClientKeyFile))
	server, client := parseCert(t, serverPEM), parseCert(t, clientPEM)
	serverAuth := x509.VerifyOptions{Roots: roots, DNSName: "gateway-controller", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	clientAuth := x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if _, err := server.Verify(serverAuth); err != nil {
		t.Errorf("server certificate: %v", err)
	}
	if _, err := client.Verify(clientAuth); err != nil {
		t.Errorf("client certificate: %v", err)
	}
	if len(client.URIs) == 0 || client.URIs[0].String() != PolicyEngineIdentity {
		t.Errorf("client certificate's first URI SAN = %v, want %s", client.URIs, PolicyEngineIdentity)
	}
	if _, err := server.Verify(clientAuth); err == nil {
		t.Error("the server certificate is accepted as a client certificate")
	}
	for name, pair := range map[string][2]string{"server": {serverPEM, serverKey}, "client": {clientPEM, clientKey}} {
		if _, err := tls.X509KeyPair([]byte(pair[0]), []byte(pair[1])); err != nil {
			t.Errorf("%s key does not match its certificate: %v", name, err)
		}
	}
	for _, path := range []string{filepath.Join(credDir, PolicyXDSServerKeyFile), filepath.Join(keyDir, PolicyXDSClientKeyFile)} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode: %v, %v", path, info, err)
		}
	}
	// Only the listener key and the two leaf keys exist, each where its owner reads it.
	var keys []string
	for _, root := range []string{dir, credDir, keyDir} {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.Contains(readFile(t, path), "PRIVATE KEY") {
				keys = append(keys, path)
			}
			return nil
		})
	}
	want := []string{filepath.Join(dir, gatewayKeyFile), filepath.Join(credDir, PolicyXDSServerKeyFile), filepath.Join(keyDir, PolicyXDSClientKeyFile)}
	if strings.Join(keys, " ") != strings.Join(want, " ") {
		t.Errorf("private keys written: %v, want %v", keys, want)
	}

	if err := WriteGateway(cfg, dir); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, PolicyXDSServerCertFile)) != serverPEM || readFile(t, filepath.Join(keyDir, PolicyXDSClientKeyFile)) != clientKey {
		t.Error("a rerun replaced the policy xDS certificates")
	}
	if err := os.Remove(filepath.Join(keyDir, PolicyXDSClientKeyFile)); err != nil {
		t.Fatal(err)
	}
	if err := WriteGateway(cfg, dir); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, PolicyXDSCAFile)) == string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})) ||
		readFile(t, filepath.Join(credDir, PolicyXDSServerKeyFile)) == serverKey {
		t.Error("a missing key did not replace the CA and both certificates")
	}
}

func TestLoadGatewayConfigCredentialAndRuntimeKeyDirsGoTogether(t *testing.T) {
	base := map[string]string{
		"CONTROLPLANE_HOST": "amp-api:9243", "ADMIN_PASSWORD": "pw", "AMP_JWKS_URL": "http://a/jwks", "HOST": "gw.localhost",
	}
	for _, only := range []string{"WORKLOAD_CREDENTIAL_DIR", "RUNTIME_KEY_DIR"} {
		_, err := LoadGatewayConfig(func(k string) string {
			if k == only {
				return "/out/dir"
			}
			return base[k]
		})
		if err == nil || !strings.Contains(err.Error(), "must be set together") {
			t.Errorf("only %s set: err = %v", only, err)
		}
	}
}

func parseCert(t *testing.T, data string) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode([]byte(data))
	if block == nil {
		t.Fatal("no PEM block")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}
