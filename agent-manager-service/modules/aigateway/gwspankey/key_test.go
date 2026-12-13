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

package gwspankey

import (
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// rsaPublic is jwk's RSA public key.
func rsaPublic(t *testing.T, jwk JWK) *rsa.PublicKey {
	t.Helper()
	n, err := base64.RawURLEncoding.DecodeString(jwk.N)
	require.NoError(t, err)
	e, err := base64.RawURLEncoding.DecodeString(jwk.E)
	require.NoError(t, err)
	return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
}

// verify checks token with the stored public key and returns its claims.
func verify(t *testing.T, token string, key Key) jwt.MapClaims {
	t.Helper()
	var jwk JWK
	require.NoError(t, json.Unmarshal([]byte(key.PublicKey), &jwk))
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(token, claims, func(tok *jwt.Token) (any, error) {
		assert.Equal(t, jwk.Kid, tok.Header["kid"])
		return rsaPublic(t, jwk), nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(Issuer), jwt.WithAudience(Audience))
	require.NoError(t, err)
	return claims
}

func TestMintSignsAGatewayKeyThatOnlyItsPublicKeyChecks(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	token, key, err := Mint("org-1", "gw-1", now)
	require.NoError(t, err)

	claims := verify(t, token, key)
	assert.Equal(t, "gw-1", claims["sub"])
	assert.Equal(t, "org-1", claims["org_id"])
	assert.Equal(t, key.ID, claims["jti"])
	assert.InDelta(t, float64(now.Unix()), claims["iat"], 0)
	assert.InDelta(t, float64(now.Add(lifetime).Unix()), claims["exp"], 0)
	assert.Equal(t, "org-1", key.OrgID)
	assert.Equal(t, "gw-1", key.GatewayID)

	var stored map[string]any
	require.NoError(t, json.Unmarshal([]byte(key.PublicKey), &stored))
	assert.ElementsMatch(t, []string{"kty", "kid", "use", "alg", "n", "e"}, keysOf(stored), "no private part is stored")

	_, other, err := Mint("org-1", "gw-1", now)
	require.NoError(t, err)
	var jwk JWK
	require.NoError(t, json.Unmarshal([]byte(other.PublicKey), &jwk))
	_, err = jwt.Parse(token, func(*jwt.Token) (any, error) { return rsaPublic(t, jwk), nil })
	require.Error(t, err, "another key's public key must not check this gateway key")
}

func TestKeysNameTheIssuerAndAudienceTheCollectorChecks(t *testing.T) {
	assert.Equal(t, obsproto.GatewayKeyIssuer, Issuer)
	assert.Equal(t, obsproto.GatewayKeyAudience, Audience)
}

func TestKeyIDReadsTheHeaderKid(t *testing.T) {
	token, key, err := Mint("org-1", "gw-1", time.Now())
	require.NoError(t, err)
	kid, err := keyID(token)
	require.NoError(t, err)
	assert.Equal(t, key.ID, kid)

	for _, bad := range []string{"", "nodots", "!!!.x.y", base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + ".x.y"} {
		_, err := keyID(bad)
		assert.Error(t, err, bad)
	}
}

func TestPlaceholderKeyNamesNoGatewayKey(t *testing.T) {
	p, err := placeholderJWK()
	require.NoError(t, err)
	assert.Regexp(t, `^none-`, p.Kid)
	assert.Equal(t, "RS256", p.Alg)
}

func TestWriteFileReplacesTheFileWithItsMode(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "jwks.json")
	require.NoError(t, writeFile(file, []byte("one"), keysFileMode))
	require.NoError(t, writeFile(file, []byte("two"), keyFileMode))
	got, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "two", string(got))
	info, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), info.Mode().Perm())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary file is left behind")

	err = writeFile(filepath.Join(dir, "missing", "jwks.json"), []byte("x"), keysFileMode)
	assert.ErrorIs(t, err, errNoFolder)
}

// keysOf is m's keys.
func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
