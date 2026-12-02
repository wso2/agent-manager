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
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// TestObsprotoNamesTheCoresWorkloadTokens: the issuer, type and audience
// observability-query checks are what the core's signer puts in a workload
// token for this module.
func TestObsprotoNamesTheCoresWorkloadTokens(t *testing.T) {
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

// TestObsprotoNamesTheCoresRefusedCredential: observability-query tells a
// refused credential by the error code the core's heartbeat answers with.
func TestObsprotoNamesTheCoresRefusedCredential(t *testing.T) {
	if obsproto.CredentialRefused != modhost.ErrInvalidCredential {
		t.Errorf("obsproto.CredentialRefused = %q, the core's = %q", obsproto.CredentialRefused, modhost.ErrInvalidCredential)
	}
}
