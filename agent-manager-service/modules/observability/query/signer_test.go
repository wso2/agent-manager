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

package query

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// newSigner is a signer with a new key in a temporary folder, and its file.
func newSigner(t *testing.T) (*Signer, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "signing-key.pem")
	s, err := LoadSigner(path)
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

// keysURL is what GET /keys answers on observability-query's handler.
func keysURL(t *testing.T, s *Signer) (int, []byte) {
	t.Helper()
	srv := NewServer(memory.New(), UserTokens{Keys: NewKeys()}, nil, slog.New(slog.DiscardHandler)).ServeKeys(s)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, obsproto.PathKeys, nil))
	return w.Code, w.Body.Bytes()
}

// jwkSet is a served JWK Set, with every member each key has.
type jwkSet struct {
	Keys []map[string]string `json:"keys"`
}

// publicKeys are the P-256 keys of a served set by kid.
func publicKeys(t *testing.T, body []byte) map[string]*ecdsa.PublicKey {
	t.Helper()
	var set jwkSet
	if err := json.Unmarshal(body, &set); err != nil {
		t.Fatal(err)
	}
	out := map[string]*ecdsa.PublicKey{}
	for _, k := range set.Keys {
		x, err1 := base64.RawURLEncoding.DecodeString(k["x"])
		y, err2 := base64.RawURLEncoding.DecodeString(k["y"])
		if err := errors.Join(err1, err2); err != nil {
			t.Fatal(err)
		}
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
		if err != nil {
			t.Fatal(err)
		}
		out[k["kid"]] = pub
	}
	return out
}

// TestSignerMakesItsKeyOnceAndKeepsIt: the first start makes the key file,
// mode 0600; a restart loads the same key, so keys signed before still verify.
func TestSignerMakesItsKeyOnceAndKeepsIt(t *testing.T) {
	first, path := newSigner(t)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("key file mode = %v, want 0600", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("the signing folder holds %d files, want only the key", len(entries))
	}
	key, err := first.SignAgentKey(testAgentKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	again, err := LoadSigner(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.kid != first.kid || !again.key.Equal(first.key) {
		t.Fatal("a restart made a new key")
	}
	_, body := keysURL(t, again)
	if _, err := verifyAgentKey(key, publicKeys(t, body)); err != nil {
		t.Errorf("a key signed before the restart: %v", err)
	}
}

// TestSignerRefusesAKeyFileOthersMayRead: a key file others may read or its
// group may change, or one that isn't a P-256 PKCS #8 key, stops the start,
// and no error holds the file. One its group may only read loads.
func TestSignerRefusesAKeyFileOthersMayRead(t *testing.T) {
	s, path := newSigner(t)
	pemBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []os.FileMode{0o644, 0o604, 0o660, 0o620} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSigner(path); err == nil || !strings.Contains(err.Error(), "0600") {
			t.Errorf("a key file of mode %v: %v, want a refusal", mode, err)
		}
	}
	if err := os.Chmod(path, 0o440); err != nil {
		t.Fatal(err)
	}
	if again, err := LoadSigner(path); err != nil || again.kid != s.kid {
		t.Errorf("a key file its group may read, as a Kubernetes Secret is mounted: %v", err)
	}
	dir := t.TempDir()
	for name, body := range map[string][]byte{
		"not PEM":     []byte("secret-file-body"),
		"another PEM": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("secret-file-body")}),
		"not PKCS #8": pem.EncodeToMemory(&pem.Block{Type: signingKeyPEM, Bytes: []byte("secret-file-body")}),
	} {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadSigner(p)
		if err == nil || strings.Contains(err.Error(), "secret-file-body") || strings.Contains(err.Error(), string(pemBytes)) {
			t.Errorf("%s: %v, want a refusal that doesn't print the file", name, err)
		}
	}
}

// TestSignersStartingTogetherKeepOneKey: a second start that finds the file
// another made loads it.
func TestSignersStartingTogetherKeepOneKey(t *testing.T) {
	first, path := newSigner(t)
	second, err := createSigningKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Equal(first.key) {
		t.Error("a second start replaced the key")
	}
}

// TestKeysURLShowsOnlyThePublicKey: the keys URL is one P-256 signing key with
// its public members only, and no private one.
func TestKeysURLShowsOnlyThePublicKey(t *testing.T) {
	s, path := newSigner(t)
	code, body := keysURL(t, s)
	if code != http.StatusOK {
		t.Fatalf("GET /keys = %d", code)
	}
	var set jwkSet
	if err := json.Unmarshal(body, &set); err != nil {
		t.Fatal(err)
	}
	if len(set.Keys) != 1 {
		t.Fatalf("keys = %s, want one", body)
	}
	members := []string{}
	for m := range set.Keys[0] {
		members = append(members, m)
	}
	want := []string{"alg", "crv", "kid", "kty", "use", "x", "y"}
	if !sameSet(members, want) {
		t.Errorf("the key's members = %v, want only %v", members, want)
	}
	if k := set.Keys[0]; k["kty"] != "EC" || k["crv"] != "P-256" || k["alg"] != "ES256" || k["use"] != "sig" || k["kid"] != s.kid {
		t.Errorf("key = %v", k)
	}
	pemBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(pemBytes)
	der, err := x509.MarshalECPrivateKey(s.key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.key.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	d := base64.RawURLEncoding.EncodeToString(raw)
	for _, secret := range []string{d, base64.StdEncoding.EncodeToString(block.Bytes), base64.StdEncoding.EncodeToString(der)} {
		if strings.Contains(string(body), secret) {
			t.Error("the keys URL holds the private key")
		}
	}
}

// sameSet reports whether a and b hold the same strings.
func sameSet(a, b []string) bool {
	m := map[string]bool{}
	for _, s := range a {
		m[s] = true
	}
	if len(m) != len(b) || len(a) != len(b) {
		return false
	}
	for _, s := range b {
		if !m[s] {
			return false
		}
	}
	return true
}

// TestKeysURLServesNoKeyWhileTheModuleIsOff: while the module is off the keys
// URL serves an empty set, so the collector verifies no key; once it is on,
// the same key is back.
func TestKeysURLServesNoKeyWhileTheModuleIsOff(t *testing.T) {
	s, _ := newSigner(t)
	module := newFakeModule()
	s.RefuseWhileOff(module)
	key, err := s.SignAgentKey(testAgentKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	module.turn(true)
	code, body := keysURL(t, s)
	if code != http.StatusOK || string(body) != `{"keys":[]}` {
		t.Errorf("keys URL while off = %d %s, want an empty set", code, body)
	}
	module.turn(false)
	_, body = keysURL(t, s)
	if _, err := verifyAgentKey(key, publicKeys(t, body)); err != nil {
		t.Errorf("a key once the module is on again: %v", err)
	}
}

// testAgentKey is an agent of org acme.
var testAgentKey = AgentKey{
	OrgID: "org-id", ProjectID: "project-id", AgentID: "agent-id", EnvironmentID: "env-id",
	Organization: "acme", Project: "shop", Agent: "bot",
}

// verifyAgentKey checks key against keys as the collector does: ES256 only,
// the agent issuer, and not expired. It returns its claims.
func verifyAgentKey(key string, keys map[string]*ecdsa.PublicKey) (jwt.MapClaims, error) {
	c := jwt.MapClaims{}
	_, err := jwt.NewParser(jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(obsproto.AgentKeyIssuer), jwt.WithExpirationRequired()).
		ParseWithClaims(key, c, func(t *jwt.Token) (any, error) {
			kid, _ := t.Header["kid"].(string)
			pub, ok := keys[kid]
			if !ok {
				return nil, errors.New("unknown kid")
			}
			return pub, nil
		})
	return c, err
}

// TestAgentKeyVerifiesAndNamesTheAgent: a span key verifies against the keys
// URL, and its claims are the core's agent key's, apart from the issuer: the
// same names, so the collector's labels don't change.
func TestAgentKeyVerifiesAndNamesTheAgent(t *testing.T) {
	s, _ := newSigner(t)
	now := time.Now().Truncate(time.Second)
	s.now = func() time.Time { return now }
	key, err := s.SignAgentKey(testAgentKey, 90*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, body := keysURL(t, s)
	c, _, err := jwt.NewParser(jwt.WithoutClaimsValidation()).ParseUnverified(key, jwt.MapClaims{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyAgentKey(key, publicKeys(t, body)); err != nil {
		t.Fatalf("the key doesn't verify against the keys URL: %v", err)
	}
	claims := c.Claims.(jwt.MapClaims)
	if jti, _ := claims["jti"].(string); jti == "" {
		t.Error("no jti")
	}
	delete(claims, "jti")
	// The core's agent key for the same agent, as agent_token_manager.go
	// makes it, with this issuer.
	want := jwt.MapClaims{
		"iss": obsproto.AgentKeyIssuer, "sub": "bot",
		"iat": float64(now.Unix()), "nbf": float64(now.Unix()), "exp": float64(now.Add(90 * 24 * time.Hour).Unix()),
		"component_uid": "agent-id", "environment_uid": "env-id", "project_uid": "project-id", "org_id": "org-id",
		"organization": "acme", "project": "shop", "agent": "bot",
	}
	if !reflect.DeepEqual(claims, want) {
		t.Errorf("claims = %v\nwant     %v", claims, want)
	}
	if c.Header["alg"] != "ES256" || c.Header["kid"] != s.kid {
		t.Errorf("header = %v", c.Header)
	}
}

// TestScoreKeyNamesTheAgentAndHoldsTheScoreMark: a score key verifies against the keys URL, names the scored agent as
// an agent's key does, lives as long as asked, and holds the claim the collector marks score spans from, which
// TestAgentKeyVerifiesAndNamesTheAgent shows no agent's key has.
func TestScoreKeyNamesTheAgentAndHoldsTheScoreMark(t *testing.T) {
	s, _ := newSigner(t)
	now := time.Now().Truncate(time.Second)
	s.now = func() time.Time { return now }
	scope := store.Scope{OrgID: "org-id", ProjectID: "project-id", AgentID: "agent-id"}
	key, err := s.SignScoreKey(scope, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, body := keysURL(t, s)
	if _, err := verifyAgentKey(key, publicKeys(t, body)); err != nil {
		t.Fatalf("the key doesn't verify against the keys URL: %v", err)
	}
	c, _, err := jwt.NewParser(jwt.WithoutClaimsValidation()).ParseUnverified(key, jwt.MapClaims{})
	if err != nil {
		t.Fatal(err)
	}
	claims := c.Claims.(jwt.MapClaims)
	delete(claims, "jti")
	want := jwt.MapClaims{
		"iss": obsproto.AgentKeyIssuer, "sub": scoreKeySubject,
		"iat": float64(now.Unix()), "nbf": float64(now.Unix()), "exp": float64(now.Add(5 * time.Minute).Unix()),
		"component_uid": "agent-id", "project_uid": "project-id", "org_id": "org-id", store.ScoreClaim: store.ScoreLabelValue,
	}
	if !reflect.DeepEqual(claims, want) {
		t.Errorf("claims = %v\nwant     %v", claims, want)
	}
	for _, bad := range []store.Scope{{ProjectID: "p", AgentID: "a"}, {OrgID: "o", AgentID: "a"}, {OrgID: "o", ProjectID: "p"}} {
		if _, err := s.SignScoreKey(bad, time.Minute); err == nil {
			t.Errorf("a score key was signed for %+v", bad)
		}
	}
	if _, err := s.SignScoreKey(scope, 0); !errors.Is(err, errLifetime) {
		t.Errorf("a score key with no lifetime: %v", err)
	}
}

// TestAgentKeyIsRefusedWithAnotherKeyOrIssuer: a key signed by another key
// pair, or with another issuer, doesn't verify.
func TestAgentKeyIsRefusedWithAnotherKeyOrIssuer(t *testing.T) {
	s, _ := newSigner(t)
	other, _ := newSigner(t)
	other.kid = s.kid
	_, body := keysURL(t, s)
	forged, err := other.SignAgentKey(testAgentKey, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyAgentKey(forged, publicKeys(t, body)); err == nil {
		t.Error("a key signed with another key pair verified")
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{"iss": "agent-manager-service", "exp": time.Now().Add(time.Hour).Unix()})
	tok.Header["kid"] = s.kid
	raw, err := tok.SignedString(s.key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyAgentKey(raw, publicKeys(t, body)); err == nil {
		t.Error("a key with the core's issuer verified")
	}
}

// TestAgentKeyLifetimeIsCapped: a lifetime that isn't positive or is over 10
// years, as the core caps an agent key's, is refused.
func TestAgentKeyLifetimeIsCapped(t *testing.T) {
	s, _ := newSigner(t)
	for _, d := range []time.Duration{0, -time.Hour, 100 * 365 * 24 * time.Hour, obsproto.MaxKeyLifetime + time.Second} {
		if _, err := s.SignAgentKey(testAgentKey, d); !errors.Is(err, errLifetime) {
			t.Errorf("lifetime %v: %v, want errLifetime", d, err)
		}
	}
	if _, err := s.SignAgentKey(testAgentKey, obsproto.MaxKeyLifetime); err != nil {
		t.Errorf("10 years: %v", err)
	}
	if _, err := s.SignAgentKey(AgentKey{OrgID: "org-id", Agent: "bot"}, time.Hour); err == nil {
		t.Error("a key with no project, agent or environment ID was signed")
	}
}
