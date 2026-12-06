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

// Package gwinit writes the AI Gateway's configuration at "amp init ai-gateway".
package gwinit

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gatewaytoken"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/initfiles"
)

//go:embed templates/config.toml
var configTemplate string

// Paths of the gateway files, relative to the output directory. config.toml names the key and
// certificate by their path inside the gateway containers, which mount the directory at /amp/gw.
const (
	GatewayConfigFile = "config.toml"
	// RuntimeConfigFile is gateway-runtime's copy of config.toml, with tracing on in workload mode.
	RuntimeConfigFile = "gateway-runtime.toml"
	// RegistrationTokenFile holds the token the gateway connects with; Agent Manager reads it to
	// register the default gateway.
	RegistrationTokenFile = "registration-token"
	// WorkloadCredentialFile, in the credential directory, holds the controller's workload credential;
	// WorkloadCredentialHashFile, in the gateway directory, holds its id and secret hash, which Agent
	// Manager registers.
	WorkloadCredentialFile     = "workload-credential"
	WorkloadCredentialHashFile = "workload-credential.sha256"
	gatewayAESKeyFile          = "aesgcm-keys/default-aesgcm256-v1.bin"
	gatewayCertFile            = "listener-certs/default-listener.crt"
	gatewayKeyFile             = "listener-certs/default-listener.key"
)

// The policy xDS link's mutual TLS files: the CA and both certificates in the gateway directory, the
// controller's server key in its credential directory and the policy engine's client key in
// gateway-runtime's key directory.
const (
	PolicyXDSCAFile         = "policy-xds/ca.crt"
	PolicyXDSServerCertFile = "policy-xds/server.crt"
	PolicyXDSClientCertFile = "policy-xds/client.crt"
	PolicyXDSServerKeyFile  = "policy-xds-server.key"
	PolicyXDSClientKeyFile  = "policy-xds-client.key"
	// PolicyEngineIdentity is the client certificate's URI SAN, the one identity the controller allows.
	PolicyEngineIdentity = "spiffe://amp/gateway-runtime/policy-engine"
	// policyXDSServerName is the controller's host name as gateway-runtime dials it.
	policyXDSServerName = "gateway-controller"
)

// WriteGateway writes the AI Gateway's config.toml and gateway-runtime.toml into dir, creating its
// encryption key, listener certificate and, unless cfg names one, its registration token on the first
// run and reusing them afterwards. A configured token replaces a kept one.
func WriteGateway(cfg *GatewayConfig, dir string) error {
	gwOwner, err := initfiles.ParseOwner(cfg.FileOwner)
	if err != nil {
		return fmt.Errorf("%sFILE_OWNER: %w", keyPrefix, err)
	}
	ampOwner, err := initfiles.ParseOwner(cfg.CoreOwner)
	if err != nil {
		return fmt.Errorf("AMP_FILE_OWNER: %w", err)
	}
	for _, sub := range []string{".", "aesgcm-keys", "listener-certs"} {
		if err := initfiles.ChownDir(filepath.Join(dir, sub), gwOwner); err != nil {
			return err
		}
	}
	if _, err := initfiles.WriteOnce(filepath.Join(dir, gatewayAESKeyFile), 0o600, gwOwner, func() ([]byte, error) {
		key := make([]byte, 32)
		_, err := rand.Read(key)
		return key, err
	}); err != nil {
		return fmt.Errorf("gateway encryption key: %w", err)
	}
	if err := writeListenerCert(dir, cfg.Host, gwOwner); err != nil {
		return fmt.Errorf("gateway listener certificate: %w", err)
	}

	tokenPath := filepath.Join(dir, RegistrationTokenFile)
	if cfg.RegistrationToken != "" {
		err = initfiles.WriteFile(tokenPath, []byte(cfg.RegistrationToken), 0o600, ampOwner)
	} else {
		var token []byte
		token, err = initfiles.WriteOnce(tokenPath, 0o600, ampOwner, func() ([]byte, error) {
			t, err := gatewaytoken.New()
			return []byte(t), err
		})
		cfg.RegistrationToken = strings.TrimSpace(string(token))
	}
	if err != nil {
		return fmt.Errorf("gateway registration token: %w", err)
	}
	if _, err := gatewaytoken.Prefix(cfg.RegistrationToken); err != nil {
		return fmt.Errorf("%s: %w", tokenPath, err)
	}
	if cfg.CredentialDir != "" {
		if err := writeWorkloadCredential(dir, cfg.CredentialDir, gwOwner, ampOwner); err != nil {
			return fmt.Errorf("gateway workload credential: %w", err)
		}
		if cfg.RuntimeKeyDir == "" {
			return fmt.Errorf("%sRUNTIME_KEY_DIR is required with %sWORKLOAD_CREDENTIAL_DIR", keyPrefix, keyPrefix)
		}
		if err := writePolicyXDSCerts(dir, cfg.CredentialDir, cfg.RuntimeKeyDir, gwOwner); err != nil {
			return fmt.Errorf("policy xDS certificates: %w", err)
		}
	}

	// Gateway spans are sent with the controller's workload token, so only workload mode traces.
	for name, tracing := range map[string]bool{GatewayConfigFile: false, RuntimeConfigFile: cfg.CredentialDir != ""} {
		content, err := RenderGatewayConfig(cfg, tracing)
		if err != nil {
			return err
		}
		if err := initfiles.WriteFile(filepath.Join(dir, name), content, 0o600, gwOwner); err != nil {
			return err
		}
	}
	return nil
}

// RenderGatewayConfig renders config.toml, with its [tracing] table on or off.
func RenderGatewayConfig(cfg *GatewayConfig, tracing bool) ([]byte, error) {
	tmpl, err := template.New("config.toml").Option("missingkey=error").
		Funcs(template.FuncMap{"q": initfiles.Quote}).Parse(configTemplate)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	data := struct {
		GatewayConfig
		Tracing bool
	}{*cfg, tracing}
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("render config.toml: %w", err)
	}
	return buf.Bytes(), nil
}

// writeWorkloadCredential creates the controller's workload credential once, readable by the controller
// only, and writes its id and secret hash into the gateway directory for Agent Manager to register.
func writeWorkloadCredential(dir, credDir string, gwOwner, ampOwner *initfiles.Owner) error {
	if err := initfiles.ChownDir(credDir, gwOwner); err != nil {
		return err
	}
	path := filepath.Join(credDir, WorkloadCredentialFile)
	raw, err := initfiles.WriteOnce(path, 0o600, gwOwner, func() ([]byte, error) {
		secret := make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, err
		}
		return []byte(uuid.Must(uuid.NewV7()).String() + "." + base64.RawURLEncoding.EncodeToString(secret)), nil
	})
	if err != nil {
		return err
	}
	id, secret, ok := strings.Cut(strings.TrimSpace(string(raw)), ".")
	if _, err := uuid.Parse(id); !ok || err != nil || secret == "" {
		return fmt.Errorf("%s is not a workload credential (<id>.<secret>)", path)
	}
	sum := sha256.Sum256([]byte(secret))
	return initfiles.WriteFile(filepath.Join(dir, WorkloadCredentialHashFile),
		[]byte(id+" "+hex.EncodeToString(sum[:])+"\n"), 0o600, ampOwner)
}

// writePolicyXDSCerts creates the policy xDS CA and the certificates it signs for the controller and the
// policy engine, and discards the CA key; it keeps them while all five files exist, else replaces them all.
func writePolicyXDSCerts(dir, credDir, keyDir string, o *initfiles.Owner) error {
	for _, d := range []string{filepath.Join(dir, filepath.Dir(PolicyXDSCAFile)), keyDir} {
		if err := initfiles.ChownDir(d, o); err != nil {
			return err
		}
	}
	type file struct {
		path string
		mode os.FileMode
		data []byte
	}
	files := []*file{
		{path: filepath.Join(dir, PolicyXDSCAFile), mode: 0o644, data: nil},
		{path: filepath.Join(dir, PolicyXDSServerCertFile), mode: 0o644, data: nil},
		{path: filepath.Join(dir, PolicyXDSClientCertFile), mode: 0o644, data: nil},
		{path: filepath.Join(credDir, PolicyXDSServerKeyFile), mode: 0o600, data: nil},
		{path: filepath.Join(keyDir, PolicyXDSClientKeyFile), mode: 0o600, data: nil},
	}
	complete := true
	for _, f := range files {
		if info, err := os.Stat(f.path); err != nil || info.Size() == 0 {
			complete = false
		}
	}
	if complete {
		for _, f := range files {
			if err := initfiles.Settle(f.path, f.mode, o); err != nil {
				return err
			}
		}
		return nil
	}

	ca, err := issueCert(&x509.Certificate{
		Subject:               pkix.Name{CommonName: "AMP policy xDS CA"},
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}, nil)
	if err != nil {
		return err
	}
	server, err := issueCert(&x509.Certificate{
		Subject:     pkix.Name{CommonName: policyXDSServerName},
		DNSNames:    []string{policyXDSServerName},
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, ca)
	if err != nil {
		return err
	}
	identity, err := url.Parse(PolicyEngineIdentity)
	if err != nil {
		return err
	}
	client, err := issueCert(&x509.Certificate{
		Subject:     pkix.Name{CommonName: "policy-engine"},
		URIs:        []*url.URL{identity},
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}, ca)
	if err != nil {
		return err
	}
	files[0].data, files[1].data, files[2].data = ca.certPEM, server.certPEM, client.certPEM
	files[3].data, files[4].data = server.keyPEM, client.keyPEM
	for _, f := range files {
		if err := initfiles.WriteFile(f.path, f.data, f.mode, o); err != nil {
			return err
		}
	}
	return nil
}

// writeListenerCert creates a self-signed certificate for the gateway's HTTPS listener once.
func writeListenerCert(dir, host string, o *initfiles.Owner) error {
	certPath, keyPath := filepath.Join(dir, gatewayCertFile), filepath.Join(dir, gatewayKeyFile)
	var keyPEM []byte
	if _, err := initfiles.WriteOnce(certPath, 0o644, o, func() ([]byte, error) {
		c, err := issueCert(&x509.Certificate{
			Subject:     pkix.Name{CommonName: host},
			DNSNames:    []string{host, "localhost"},
			KeyUsage:    x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}, nil)
		if err != nil {
			return nil, err
		}
		keyPEM = c.keyPEM
		return c.certPEM, nil
	}); err != nil {
		return err
	}
	if keyPEM != nil {
		return initfiles.WriteFile(keyPath, keyPEM, 0o600, o)
	}
	return initfiles.Settle(keyPath, 0o600, o)
}

// issued is a certificate and its new key, parsed and as PEM.
type issued struct {
	cert            *x509.Certificate
	key             *ecdsa.PrivateKey
	certPEM, keyPEM []byte
}

// issueCert creates a P-256 key and a certificate for it from tmpl, valid for 825 days, signed by parent
// or, with no parent, by itself.
func issueCert(tmpl *x509.Certificate, parent *issued) (*issued, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	tmpl.SerialNumber = serial
	tmpl.NotBefore, tmpl.NotAfter = time.Now().Add(-time.Hour), time.Now().AddDate(0, 0, 825)
	signerCert, signerKey := tmpl, key
	if parent != nil {
		signerCert, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signerCert, &key.PublicKey, signerKey)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return &issued{
		cert:    cert,
		key:     key,
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
	}, nil
}

// GatewayConfig is everything the AI Gateway files depend on.
type GatewayConfig struct {
	// ControlPlaneHost is host:port of Agent Manager's gateway WebSocket listener.
	ControlPlaneHost string
	// RegistrationToken is the gateway's control-plane token; generated and kept when empty.
	RegistrationToken string
	AdminPassword     string
	AMPJWKSURL        string
	// ThunderIssuer and ThunderJWKSURL are the platform identity provider's token
	// issuer and key set, seeded as the ThunderKeyManager key manager. Both are
	// optional, but go together: without them the gateway trusts no platform
	// identity provider, so Agent Identity on MCP proxies cannot be used there.
	ThunderIssuer  string
	ThunderJWKSURL string
	// Host is the gateway's public host name (MCP auth metadata, listener certificate).
	Host         string
	ListenerPort int
	// FileOwner is the "uid:gid" the gateway's files are given, and CoreOwner
	// the one the registration token is given, which the core reads.
	FileOwner string
	CoreOwner string
	// CredentialDir is where the controller's workload credential and policy xDS server key are written;
	// empty writes none. With it set, the controller connects in workload mode instead of with the
	// registration token, and the policy xDS link uses mutual TLS.
	CredentialDir string
	// RuntimeKeyDir is where the policy engine's policy xDS client key is written; set with CredentialDir.
	RuntimeKeyDir string
}

// keyPrefix is how the module's settings are named in the environment.
const keyPrefix = "MODULE_AI_GATEWAY_"

// LoadGatewayConfig reads the AI Gateway inputs from the module's settings.
func LoadGatewayConfig(get func(key string) string) (*GatewayConfig, error) {
	r := &settings{get: get}
	cfg := &GatewayConfig{
		ControlPlaneHost:  r.required("CONTROLPLANE_HOST"),
		RegistrationToken: r.str("DEFAULT_GATEWAY_TOKEN"),
		AdminPassword:     r.required("ADMIN_PASSWORD"),
		AMPJWKSURL:        r.required("AMP_JWKS_URL"),
		ThunderIssuer:     strings.TrimRight(r.str("THUNDER_ISSUER"), "/"),
		ThunderJWKSURL:    r.str("THUNDER_JWKS_URL"),
		Host:              r.required("HOST"),
		ListenerPort:      r.port("LISTENER_PORT", 19080),
		FileOwner:         r.str("FILE_OWNER"),
		CredentialDir:     r.str("WORKLOAD_CREDENTIAL_DIR"),
		RuntimeKeyDir:     r.str("RUNTIME_KEY_DIR"),
	}
	if (cfg.CredentialDir == "") != (cfg.RuntimeKeyDir == "") {
		r.errs = append(r.errs, fmt.Errorf("%sWORKLOAD_CREDENTIAL_DIR and %sRUNTIME_KEY_DIR must be set together", keyPrefix, keyPrefix))
	}
	if (cfg.ThunderIssuer == "") != (cfg.ThunderJWKSURL == "") {
		r.errs = append(r.errs, fmt.Errorf("%sTHUNDER_ISSUER and %sTHUNDER_JWKS_URL must be set together", keyPrefix, keyPrefix))
	}
	if cfg.RegistrationToken != "" {
		if _, err := gatewaytoken.Prefix(cfg.RegistrationToken); err != nil {
			r.errs = append(r.errs, fmt.Errorf("%sDEFAULT_GATEWAY_TOKEN: %w", keyPrefix, err))
		}
	}
	return cfg, errors.Join(r.errs...)
}

// settings reads the module's settings, collecting every problem so they are
// reported together.
type settings struct {
	get  func(string) string
	errs []error
}

func (r *settings) str(key string) string { return strings.TrimSpace(r.get(key)) }

func (r *settings) required(key string) string {
	v := r.str(key)
	if v == "" {
		r.errs = append(r.errs, fmt.Errorf("%s%s is required", keyPrefix, key))
	}
	return v
}

func (r *settings) port(key string, def int) int {
	v := r.str(key)
	if v == "" {
		return def
	}
	p, err := strconv.Atoi(v)
	if err != nil || p < 1 || p > 65535 {
		r.errs = append(r.errs, fmt.Errorf("%s%s: %q is not a port", keyPrefix, key, v))
		return def
	}
	return p
}
