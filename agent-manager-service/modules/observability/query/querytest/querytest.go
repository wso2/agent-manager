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

// Package querytest signs tokens as the core does, and writes the keys file
// that verifies them, for tests of observability-query.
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

// Issuer and Audience are those of a user token from file login.
const (
	Issuer          = "amp-file-auth"
	Audience string = "urn:wso2:amp"
)

// User are the claims of a user of org who may read traces and their scores,
// signed in with file login at now. The organization's ID is its name with "-id" added.
func User(org string, now time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"iss": Issuer, "sub": "jane@" + org, "aud": Audience, "iat": now.Unix(), "exp": now.Add(8 * time.Hour).Unix(),
		"scope": "amp:agent:read " + obsproto.UserTracesScope + " " + obsproto.UserScoresScope, "ouId": org + "-id", "ouHandle": org,
	}
}

// AgentKey are the claims of the key org's agent sends spans with.
func AgentKey(org, project, agent string, now time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"iss": "agent-manager-service", "sub": agent + "-id", "iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"org_id": org + "-id", "project_uid": project + "-id", "component_uid": agent + "-id", "environment_uid": "env-id",
		"organization": org, "project": project, "agent": agent,
	}
}

// Heartbeat are the claims of observability-query's heartbeat token in org.
func Heartbeat(org string, now time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"iss": "agent-manager-service/workload", "sub": "observability-query", "aud": "amp-module:" + obsproto.Module, "jti": "jti-1",
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(15 * time.Minute).Unix(), "org_id": org + "-id",
		"mod": obsproto.Module, "wl": "observability-query", "inst": "q-1",
		"scope": obsproto.ScopeTracesDelete + " " + obsproto.ScopeHealthReport,
	}
}

// Sign signs c with RS256; edit changes the token before it is signed.
func (s Signer) Sign(tb testing.TB, c jwt.MapClaims, edit ...func(*jwt.Token)) string {
	tb.Helper()
	return s.SignWith(tb, jwt.SigningMethodRS256, s.Key, c, edit...)
}

// SignWith signs c with method and key, naming s's key.
func (s Signer) SignWith(tb testing.TB, method jwt.SigningMethod, key any, c jwt.MapClaims, edit ...func(*jwt.Token)) string {
	tb.Helper()
	tok := jwt.NewWithClaims(method, c)
	tok.Header["kid"] = s.Kid
	for _, e := range edit {
		e(tok)
	}
	raw, err := tok.SignedString(key)
	if err != nil {
		tb.Fatal(err)
	}
	return raw
}
