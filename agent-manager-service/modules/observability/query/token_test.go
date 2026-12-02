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
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

func TestVerifyReadsTheScopeFromTheToken(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	c := readToken("acme", "shop", "bot")
	c.Extra[obsproto.ClaimEnvironmentID] = "dev-id"
	c.Extra[obsproto.ClaimEnvironment] = "dev"
	got, user, err := keys.verify(core.Sign(t, c), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if user != "u1" {
		t.Errorf("principal = %q, want the subject's u1", user)
	}
	want := store.Scope{
		OrgID: "acme-id", ProjectID: "shop-id", AgentID: "bot-id", EnvironmentID: "dev-id",
		Names: store.Names{Org: "acme", Project: "shop", Agent: "bot", Environment: "dev"},
	}
	if got != want {
		t.Errorf("scope = %+v, want %+v", got, want)
	}
}

func TestVerifyRefusals(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	other := querytest.NewSigner(t, "k1")
	valid := func() querytest.Claims { return readToken("acme", "shop", "bot") }
	signed := func(edit func(*querytest.Claims)) string {
		c := valid()
		edit(&c)
		return core.Sign(t, c)
	}
	for name, raw := range map[string]string{
		"empty":            "",
		"not a JWT":        "abc.def.ghi",
		"too long":         strings.Repeat("a", maxTokenBytes+1),
		"expired":          signed(func(c *querytest.Claims) { c.ExpiresAt = jwt.NewNumericDate(testNow.Add(-time.Second)) }),
		"expiring now":     signed(func(c *querytest.Claims) { c.ExpiresAt = jwt.NewNumericDate(testNow) }),
		"no expiry":        signed(func(c *querytest.Claims) { c.ExpiresAt = nil }),
		"not yet valid":    signed(func(c *querytest.Claims) { c.NotBefore = jwt.NewNumericDate(testNow.Add(2 * time.Minute)) }),
		"forged signature": other.Sign(t, valid()),
		"unknown kid":      querytest.NewSigner(t, "k2").Sign(t, valid()),
		"wrong audience": signed(func(c *querytest.Claims) {
			c.Audience = jwt.ClaimStrings{"amp-module:ai-gateway"}
		}),
		"no audience":          signed(func(c *querytest.Claims) { c.Audience = nil }),
		"agent key issuer":     signed(func(c *querytest.Claims) { c.Issuer = "agent-manager-service" }),
		"another module":       signed(func(c *querytest.Claims) { c.Module = "ai-gateway" }),
		"no traces.read":       signed(func(c *querytest.Claims) { c.Scope = "traces.delete" }),
		"a workload's subject": signed(func(c *querytest.Claims) { c.Subject = "observability-query" }),
		"heartbeat token": signed(func(c *querytest.Claims) {
			c.Name, c.Instance, c.Subject, c.Scope = "observability-query", "q-1", "observability-query", "traces.delete health.report"
		}),
		"heartbeat token with traces.read": signed(func(c *querytest.Claims) { c.Name, c.Instance = "observability-query", "q-1" }),
		"no organization":                  signed(func(c *querytest.Claims) { c.OrgID = "" }),
		"no agent":                         signed(func(c *querytest.Claims) { delete(c.Extra, obsproto.ClaimAgentID) }),
		"no project name":                  signed(func(c *querytest.Claims) { delete(c.Extra, obsproto.ClaimProject) }),
		"environment ID without its name":  signed(func(c *querytest.Claims) { c.Extra[obsproto.ClaimEnvironmentID] = "dev-id" }),
		"wrong typ":                        core.Sign(t, valid(), func(tok *jwt.Token) { tok.Header["typ"] = "JWT" }),
		"no typ":                           core.Sign(t, valid(), func(tok *jwt.Token) { delete(tok.Header, "typ") }),
		"no kid":                           core.Sign(t, valid(), func(tok *jwt.Token) { delete(tok.Header, "kid") }),
	} {
		if _, _, err := keys.verify(raw, testNow); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestVerifyRefusesAlgorithmSwaps(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	c := readToken("acme", "shop", "bot")

	none := jwt.NewWithClaims(jwt.SigningMethodNone, c)
	none.Header["kid"], none.Header["typ"] = "k1", obsproto.TokenType
	raw, err := none.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := keys.verify(raw, testNow); err == nil {
		t.Error("alg none: accepted")
	}

	// HS256 keyed with the public key's bytes, the classic confusion.
	hs := jwt.NewWithClaims(jwt.SigningMethodHS256, c)
	hs.Header["kid"], hs.Header["typ"] = "k1", obsproto.TokenType
	raw, err = hs.SignedString(core.Key.N.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := keys.verify(raw, testNow); err == nil {
		t.Error("alg HS256: accepted")
	}
}

func TestVerifyRefusesATamperedPayload(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	parts := strings.Split(core.Sign(t, readToken("acme", "shop", "bot")), ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	parts[1] = base64.RawURLEncoding.EncodeToString(bytes.ReplaceAll(payload, []byte("bot-id"), []byte("bob-id")))
	if _, _, err := keys.verify(strings.Join(parts, "."), testNow); err == nil {
		t.Error("a token naming another agent after signing: accepted")
	}
}

func TestVerifyAllowances(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	c := readToken("acme", "shop", "bot")
	c.NotBefore = jwt.NewNumericDate(testNow.Add(30 * time.Second))
	c.Audience = jwt.ClaimStrings{"amp-module:evaluation", obsproto.TokenAudience}
	c.Scope = "traces.read evaluation:runs.read"
	if _, _, err := keys.verify(core.Sign(t, c), testNow); err != nil {
		t.Errorf("a token from a core 30 s ahead, with more audiences and scopes: %v", err)
	}
}

// TestKeysAreReadOnlyFromMemory: with the keys file gone, known keys still
// verify and an unknown kid is refused, so no token makes the service read
// or fetch keys.
func TestKeysAreReadOnlyFromMemory(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, path := loadKeys(t, core)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := keys.verify(core.Sign(t, readToken("acme", "shop", "bot")), testNow); err != nil {
		t.Errorf("a known key with the file gone: %v", err)
	}
	if _, _, err := keys.verify(querytest.NewSigner(t, "k9").Sign(t, readToken("acme", "shop", "bot")), testNow); err == nil {
		t.Error("an unknown kid: accepted")
	}
}

func TestLoadKeysRefusesABadFile(t *testing.T) {
	dir := t.TempDir()
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"not JSON":          "secret-response-body",
		"no keys":           `{"keys":[]}`,
		"no RSA key":        `{"keys":[{"kty":"EC","kid":"k1","crv":"P-256","x":"AA","y":"AA"}]}`,
		"an encryption key": `{"keys":[` + jwkJSON(t, querytest.NewSigner(t, "k1"), "enc") + `]}`,
		"a 1024-bit key":    `{"keys":[` + jwkJSON(t, querytest.Signer{Kid: "k1", Key: small}, "sig") + `]}`,
	} {
		path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := LoadKeys(path, slog.New(slog.DiscardHandler))
		if err == nil || strings.Contains(err.Error(), "secret-response-body") {
			t.Errorf("%s: LoadKeys = %v, want a refusal that doesn't print the file", name, err)
		}
	}
	if _, err := LoadKeys(filepath.Join(dir, "missing"), slog.New(slog.DiscardHandler)); err == nil {
		t.Error("a missing file: loaded")
	}
}

// jwkJSON is s's public key as one JWK with use.
func jwkJSON(t *testing.T, s querytest.Signer, use string) string {
	t.Helper()
	j := s.JWK()
	return `{"kty":"RSA","kid":"` + j["kid"] + `","use":"` + use + `","n":"` + j["n"] + `","e":"` + j["e"] + `"}`
}

// TestWatchPicksUpANewKeyAndKeepsTheLastGoodOnABadFile: a rotated keys file
// is read within the interval; a bad one keeps the keys that were good.
func TestWatchPicksUpANewKeyAndKeepsTheLastGoodOnABadFile(t *testing.T) {
	old, rotated := querytest.NewSigner(t, "k1"), querytest.NewSigner(t, "k2")
	keys, path := loadKeys(t, old)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go keys.Watch(ctx, 10*time.Millisecond)

	querytest.WriteKeySet(t, path, old, rotated)
	token := rotated.Sign(t, readToken("acme", "shop", "bot"))
	waitFor(t, func() bool { _, _, err := keys.verify(token, testNow); return err == nil }, "the rotated key")

	if err := os.WriteFile(path, []byte(`{"error":"cut off`), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, _, err := keys.verify(token, testNow); err != nil {
		t.Errorf("after a bad keys file: %v, want the last good keys kept", err)
	}
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
