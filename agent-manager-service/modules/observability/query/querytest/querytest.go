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

// Package querytest signs tokens as the core signs workload tokens, and
// writes the keys file that verifies them, for tests of observability-query.
package querytest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// Signer is a key tokens are signed with, under Kid.
type Signer struct {
	Kid string
	Key *rsa.PrivateKey
}

// NewSigner is a new 2048-bit key named kid.
func NewSigner(tb testing.TB, kid string) Signer {
	tb.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		tb.Fatal(err)
	}
	return Signer{Kid: kid, Key: key}
}

// JWK is the signer's public key as the core's JWKS has it.
func (s Signer) JWK() map[string]string {
	return map[string]string{
		"kty": "RSA", "kid": s.Kid, "use": "sig", "alg": "RS256",
		"n": base64.RawURLEncoding.EncodeToString(s.Key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(s.Key.E)).Bytes()),
	}
}

// KeySet is the signers' public keys as a JWK Set, as the core serves it.
func KeySet(tb testing.TB, signers ...Signer) []byte {
	tb.Helper()
	keys := []map[string]string{}
	for _, s := range signers {
		keys = append(keys, s.JWK())
	}
	b, err := json.Marshal(map[string]any{"keys": keys})
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

// WriteKeySet writes the signers' public keys to path, as observability-query does.
func WriteKeySet(tb testing.TB, path string, signers ...Signer) {
	tb.Helper()
	if err := os.WriteFile(path, KeySet(tb, signers...), 0o644); err != nil {
		tb.Fatal(err)
	}
}

// Claims are a workload token's claims, as the core signs them.
type Claims struct {
	jwt.RegisteredClaims
	Module   string            `json:"mod"`
	Name     string            `json:"wl,omitempty"`
	Instance string            `json:"inst,omitempty"`
	OrgID    string            `json:"org_id,omitempty"`
	Scope    string            `json:"scope"`
	Extra    map[string]string `json:"ext,omitempty"`
}

// Read are a read token's claims for org's agent in project, valid for 15
// minutes from now. Each ID is the name with "-id" added.
func Read(org, project, agent string, now time.Time) Claims {
	return Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: obsproto.TokenIssuer, Subject: obsproto.UserSubject("u1"),
			Audience: jwt.ClaimStrings{obsproto.TokenAudience}, ID: "jti-1",
			IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(15 * time.Minute)),
		},
		Module: obsproto.Module, OrgID: org + "-id", Scope: obsproto.ScopeTracesRead,
		Extra: map[string]string{
			obsproto.ClaimProjectID: project + "-id", obsproto.ClaimAgentID: agent + "-id",
			obsproto.ClaimOrg: org, obsproto.ClaimProject: project, obsproto.ClaimAgent: agent,
		},
	}
}

// Heartbeat are the claims of observability-query's heartbeat token in org.
func Heartbeat(org string, now time.Time) Claims {
	c := Read(org, "shop", "bot", now)
	c.Name, c.Instance, c.Subject = "observability-query", "q-1", "observability-query"
	c.Scope = obsproto.ScopeTracesDelete + " " + obsproto.ScopeHealthReport + " " + obsproto.ScopeKeysRead
	c.Extra = nil
	return c
}

// Sign signs c as the core signs workload tokens; edit changes the token
// before it is signed.
func (s Signer) Sign(tb testing.TB, c Claims, edit ...func(*jwt.Token)) string {
	tb.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
	tok.Header["kid"] = s.Kid
	tok.Header["typ"] = obsproto.TokenType
	for _, e := range edit {
		e(tok)
	}
	raw, err := tok.SignedString(s.Key)
	if err != nil {
		tb.Fatal(err)
	}
	return raw
}
