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
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// coreSigner is the core's workload token signer, with a key of its own.
func coreSigner(t *testing.T) services.WorkloadTokenSigner {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := config.JWTSigningConfig{
		PrivateKeyPath:       write("private.pem", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		PublicKeysConfigPath: write("keys.json", []byte(`{"keys":[{"kid":"k1","algorithm":"RS256","publicKeyPath":"public.pem"}]}`)),
		ActiveKeyID:          "k1",
	}
	write("public.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))
	svc, err := services.NewAgentTokenManagerService(nil, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	signer, ok := svc.(services.WorkloadTokenSigner)
	if !ok {
		t.Fatal("the core's token service signs no workload tokens")
	}
	return signer
}

// TestObsprotoNamesTheCoresWorkloadTokens: the issuer, type and audience
// observability-query checks are what the core's signer puts in a workload
// token for this module.
func TestObsprotoNamesTheCoresWorkloadTokens(t *testing.T) {
	signer := coreSigner(t)
	raw, _, err := signer.IssueWorkload(modkit.Workload{
		Module: obsproto.Module, Subject: obsproto.UserSubject("u1"), Scopes: []string{obsproto.ScopeTracesRead},
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var claims jwt.RegisteredClaims
	tok, _, err := jwt.NewParser().ParseUnverified(raw, &claims)
	if err != nil {
		t.Fatal(err)
	}
	if typ := tok.Header["typ"]; typ != obsproto.TokenType {
		t.Errorf("the core's typ = %v, obsproto.TokenType = %q", typ, obsproto.TokenType)
	}
	if claims.Issuer != obsproto.TokenIssuer {
		t.Errorf("the core's iss = %q, obsproto.TokenIssuer = %q", claims.Issuer, obsproto.TokenIssuer)
	}
	if !slices.Contains(claims.Audience, obsproto.TokenAudience) {
		t.Errorf("the core's aud = %v, want obsproto.TokenAudience %q in it", claims.Audience, obsproto.TokenAudience)
	}
}

// TestObsprotoNamesTheGatewayControllersToken: the issuer, audience,
// workload and claims the collector's gateway intake checks are what the
// core's signer puts in the token of the AI Gateway's gateway controller.
func TestObsprotoNamesTheGatewayControllersToken(t *testing.T) {
	var spec *modkit.WorkloadSpec
	for _, m := range modkit.Registered() {
		if mf := m.Manifest(); mf.Name == gwperm.Module {
			for i := range mf.Workloads {
				if mf.Workloads[i].Name == obsproto.GatewayWorkload {
					spec = &mf.Workloads[i]
				}
			}
		}
	}
	if spec == nil {
		t.Fatalf("the %s module declares no %s workload", gwperm.Module, obsproto.GatewayWorkload)
	}
	if obsproto.GatewayModule != gwperm.Module {
		t.Errorf("obsproto.GatewayModule = %q, the AI Gateway's = %q", obsproto.GatewayModule, gwperm.Module)
	}
	raw, _, err := coreSigner(t).IssueWorkload(modkit.Workload{
		Module: gwperm.Module, Name: spec.Name, Subject: "gateway-1", OrgID: "org-1",
		Scopes: append(slices.Clone(spec.Scopes), obsproto.ScopeSpansWrite),
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(raw, claims); err != nil {
		t.Fatal(err)
	}
	if iss, _ := claims.GetIssuer(); iss != obsproto.TokenIssuer {
		t.Errorf("the core's iss = %q, obsproto.TokenIssuer = %q", iss, obsproto.TokenIssuer)
	}
	if aud, _ := claims.GetAudience(); !slices.Equal(aud, []string{obsproto.GatewayTokenAudience}) {
		t.Errorf("the core's aud = %v, obsproto.GatewayTokenAudience = %q", aud, obsproto.GatewayTokenAudience)
	}
	// The claims the intake reads: auth.claims.wl, .scope and .org_id.
	if claims["wl"] != obsproto.GatewayWorkload {
		t.Errorf("the core's wl = %v, obsproto.GatewayWorkload = %q", claims["wl"], obsproto.GatewayWorkload)
	}
	if scope, _ := claims["scope"].(string); !slices.Contains(strings.Split(scope, " "), obsproto.ScopeSpansWrite) {
		t.Errorf("the core's scope = %v, want %q in it, space-separated", claims["scope"], obsproto.ScopeSpansWrite)
	}
	if claims["org_id"] != "org-1" {
		t.Errorf("the core's org_id = %v, want org-1", claims["org_id"])
	}
}

// TestObsprotoNamesTheCoresRefusedCredential: observability-query tells a
// refused credential by the error code the core's heartbeat answers with.
func TestObsprotoNamesTheCoresRefusedCredential(t *testing.T) {
	if obsproto.CredentialRefused != modhost.ErrInvalidCredential {
		t.Errorf("obsproto.CredentialRefused = %q, the core's = %q", obsproto.CredentialRefused, modhost.ErrInvalidCredential)
	}
}
