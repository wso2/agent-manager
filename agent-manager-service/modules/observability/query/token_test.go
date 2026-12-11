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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
)

func TestVerifyReadsTheOrganizationFromTheToken(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	if org, err := fileLogin(keys).verify(userToken(t, core, "acme"), testNow); err != nil || org != "acme-id" {
		t.Errorf("verify = %q, %v; want acme-id", org, err)
	}
}

// with is c with claim changed to v, or removed when v is nil.
func with(c jwt.MapClaims, claim string, v any) jwt.MapClaims {
	if c[claim] = v; v == nil {
		delete(c, claim)
	}
	return c
}

// TestVerifyRefusals: anything but a good user token is refused, and a good
// one needs an organization and the permission to read traces.
func TestVerifyRefusals(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	user := func() jwt.MapClaims { return querytest.User("acme", testNow) }
	signed := func(claim string, v any) string { return core.Sign(t, with(user(), claim, v)) }
	public, err := x509.MarshalPKIXPublicKey(&core.Key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	workload := func(tok *jwt.Token) { tok.Header["typ"] = "amp-workload+jwt" }
	users := fileLogin(keys)
	for name, tc := range map[string]struct {
		raw  string
		want error
	}{
		"empty":                  {"", errToken},
		"not a JWT":              {"abc.def.ghi", errToken},
		"too long":               {strings.Repeat("a", maxTokenBytes+1), errToken},
		"another issuer":         {signed("iss", "https://idp.example.com"), errToken},
		"no issuer":              {signed("iss", nil), errToken},
		"another audience":       {signed("aud", "another-api"), errToken},
		"no audience":            {signed("aud", nil), errToken},
		"expired":                {signed("exp", testNow.Add(-time.Second).Unix()), errToken},
		"expiring now":           {signed("exp", testNow.Unix()), errToken},
		"no expiry":              {signed("exp", nil), errToken},
		"not yet valid":          {signed("nbf", testNow.Add(2*time.Minute).Unix()), errToken},
		"issued in the future":   {signed("iat", testNow.Add(2*time.Minute).Unix()), errToken},
		"another's signature":    {userToken(t, querytest.NewSigner(t, "k1"), "acme"), errToken},
		"unknown kid":            {userToken(t, querytest.NewSigner(t, "k2"), "acme"), errToken},
		"no kid":                 {core.Sign(t, user(), func(tok *jwt.Token) { delete(tok.Header, "kid") }), errToken},
		"unsigned":               {core.SignWith(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, user()), errToken},
		"HS256, public key":      {core.SignWith(t, jwt.SigningMethodHS256, public, user()), errToken},
		"HS256, modulus":         {core.SignWith(t, jwt.SigningMethodHS256, core.Key.N.Bytes(), user()), errToken},
		"PS256":                  {core.SignWith(t, jwt.SigningMethodPS256, core.Key, user()), errToken},
		"ES256":                  {core.SignWith(t, jwt.SigningMethodES256, ec, user()), errToken},
		"an agent key":           {core.Sign(t, querytest.AgentKey("acme", "shop", "bot", testNow)), errToken},
		"a heartbeat token":      {core.Sign(t, querytest.Heartbeat("acme", testNow), workload), errToken},
		"no permission":          {signed("scope", "amp:agent:read"), errPermission},
		"no scope":               {signed("scope", nil), errPermission},
		"a longer permission":    {signed("scope", obsproto.UserTracesScope+"er"), errPermission},
		"a heartbeat's scope":    {signed("scope", obsproto.ScopeTracesDelete), errPermission},
		"no organization":        {signed("ouId", nil), errPermission},
		"an empty organization":  {signed("ouId", ""), errPermission},
		"no permission, expired": {core.Sign(t, with(with(user(), "scope", ""), "exp", testNow.Unix())), errToken},
	} {
		if org, err := users.verify(tc.raw, testNow); !errors.Is(err, tc.want) || org != "" {
			t.Errorf("%s: verify = %q, %v; want %v", name, org, err, tc.want)
		}
	}
	if _, err := (UserTokens{Keys: keys}).verify(userToken(t, core, "acme"), testNow); !errors.Is(err, errToken) {
		t.Errorf("no issuer or audience configured: %v, want every token refused", err)
	}
}

func TestVerifyRefusesATamperedPayload(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	parts := strings.Split(userToken(t, core, "acme"), ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	parts[1] = base64.RawURLEncoding.EncodeToString(bytes.ReplaceAll(payload, []byte("acme-id"), []byte("evil-id")))
	if _, err := fileLogin(keys).verify(strings.Join(parts, "."), testNow); err == nil {
		t.Error("a token naming another organization after signing: accepted")
	}
}

func TestVerifyAllowances(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	ahead := testNow.Add(30 * time.Second).Unix()
	c := with(with(querytest.User("acme", testNow), "nbf", ahead), "iat", ahead)
	c["aud"] = []string{"another-api", querytest.Audience}
	users := fileLogin(keys)
	users.Issuers = append([]string{"https://idp.example.com"}, users.Issuers...)
	for _, method := range []jwt.SigningMethod{jwt.SigningMethodRS256, jwt.SigningMethodRS384, jwt.SigningMethodRS512} {
		if _, err := users.verify(core.SignWith(t, method, core.Key, c), testNow); err != nil {
			t.Errorf("%s: a token from a clock 30 s ahead, with another audience too: %v", method.Alg(), err)
		}
	}
}

// TestVerifyMatchesAudiencesAsTheCoreDoes: the token's audience, trimmed, matches an entry ending in * by prefix, any other exactly.
func TestVerifyMatchesAudiencesAsTheCoreDoes(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	keys, _ := loadKeys(t, core)
	users := fileLogin(keys)
	users.Audiences = []string{"urn:tenant:*", "amctl"}
	for aud, want := range map[string]error{
		"urn:tenant:console": nil,
		"amctl":              nil,
		" amctl ":            nil,
		"amctl-cli":          errToken,
		"urn:tenant":         errToken,
		"urn:other:console":  errToken,
	} {
		if _, err := users.verify(core.Sign(t, with(querytest.User("acme", testNow), "aud", aud)), testNow); !errors.Is(err, want) {
			t.Errorf("audience %q: err = %v, want %v", aud, err, want)
		}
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
	if !verifies(t, keys, core) {
		t.Error("a known key with the file gone: refused")
	}
	if verifies(t, keys, querytest.NewSigner(t, "k9")) {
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
		_, err := LoadKeys(path)
		if err == nil || strings.Contains(err.Error(), "secret-response-body") {
			t.Errorf("%s: LoadKeys = %v, want a refusal that doesn't print the file", name, err)
		}
	}
	if _, err := LoadKeys(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing file: loaded")
	}
}

// jwkJSON is s's public key as one JWK with use.
func jwkJSON(t *testing.T, s querytest.Signer, use string) string {
	t.Helper()
	j := s.JWK()
	return `{"kty":"RSA","kid":"` + j["kid"] + `","use":"` + use + `","n":"` + j["n"] + `","e":"` + j["e"] + `"}`
}
