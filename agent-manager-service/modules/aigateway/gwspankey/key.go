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

// Package gwspankey makes and cancels gateway keys: the pass a gateway sends
// with its spans, which the observability collector checks against the
// public keys this package writes to a file.
package gwspankey

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// Issuer and Audience name a gateway key; the collector's gateway intake
// accepts only these.
const (
	Issuer   = "agent-manager-ai-gateway"
	Audience = "amp-gateway-spans"
)

// lifetime is how long a gateway key is valid: it never runs out in practice,
// and is cancelled by removing its public key.
const lifetime = 100 * 365 * 24 * time.Hour

// rsaBits is the size of each gateway key's RSA key.
const rsaBits = 2048

// Key is a gateway key's public half, as stored.
type Key struct {
	ID        string    `gorm:"column:id;primaryKey"`
	OrgID     string    `gorm:"column:org_id"`
	GatewayID string    `gorm:"column:gateway_id"`
	PublicKey string    `gorm:"column:public_key"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// TableName is the module's span keys table.
func (Key) TableName() string { return "mod_ai_gateway_gateway_span_keys" }

// JWK is one public key of a key set.
type JWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// Mint makes a key pair, signs a gateway key for the gateway with it and
// drops the private key; it returns the gateway key and the public half.
func Mint(orgID, gatewayID string, now time.Time) (string, Key, error) {
	priv, err := rsa.GenerateKey(rand.Reader, rsaBits)
	if err != nil {
		return "", Key{}, fmt.Errorf("generate gateway key: %w", err)
	}
	id := uuid.NewString()
	now = now.UTC().Truncate(time.Second)
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss":    Issuer,
		"aud":    Audience,
		"sub":    gatewayID,
		"org_id": orgID,
		"jti":    id,
		"iat":    now.Unix(),
		"nbf":    now.Unix(),
		"exp":    now.Add(lifetime).Unix(),
	})
	tok.Header["kid"] = id
	signed, err := tok.SignedString(priv)
	if err != nil {
		return "", Key{}, fmt.Errorf("sign gateway key: %w", err)
	}
	pub, err := json.Marshal(publicJWK(id, &priv.PublicKey))
	if err != nil {
		return "", Key{}, err
	}
	return signed, Key{ID: id, OrgID: orgID, GatewayID: gatewayID, PublicKey: string(pub), CreatedAt: now}, nil
}

// placeholderJWK is a public key whose private key is dropped, so it checks
// nothing; it keeps a key set with no gateway keys from being empty.
func placeholderJWK() (JWK, error) {
	priv, err := rsa.GenerateKey(rand.Reader, rsaBits)
	if err != nil {
		return JWK{}, err
	}
	return publicJWK("none-"+uuid.NewString(), &priv.PublicKey), nil
}

// PlaceholderKeySet is a keys file holding only a key nothing can sign for.
func PlaceholderKeySet() ([]byte, error) {
	p, err := placeholderJWK()
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(struct {
		Keys []JWK `json:"keys"`
	}{Keys: []JWK{p}})
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// publicJWK is pub as an RS256 signing JWK named id.
func publicJWK(id string, pub *rsa.PublicKey) JWK {
	return JWK{
		Kty: "RSA", Kid: id, Use: "sig", Alg: "RS256",
		N: base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		E: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}
}

// keyID reads the kid of a gateway key's header without checking the key.
func keyID(token string) (string, error) {
	header, _, ok := strings.Cut(token, ".")
	if !ok {
		return "", errors.New("not a gateway key")
	}
	raw, err := base64.RawURLEncoding.DecodeString(header)
	if err != nil {
		return "", fmt.Errorf("gateway key header: %w", err)
	}
	var h struct {
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		return "", fmt.Errorf("gateway key header: %w", err)
	}
	if h.Kid == "" {
		return "", errors.New("gateway key names no key")
	}
	return h.Kid, nil
}
