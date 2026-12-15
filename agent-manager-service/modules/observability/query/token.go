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
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// maxTokenBytes caps a bearer token; a user token lists all its permissions.
const maxTokenBytes = 16 << 10

// minKeyBits is the smallest RSA key a downloaded key set may hold.
const minKeyBits = 2048

// issueSkew is how far ahead of this host's clock a token's iat and nbf may
// be, for an issuer whose clock runs ahead. Expiry has no allowance.
const issueSkew = time.Minute

var (
	// errToken refuses a token; callers learn nothing more.
	errToken = errors.New("invalid token")
	// errPermission is a good token without the scope the route needs.
	errPermission = errors.New("the token lacks the permission")
	// errNoKeys is any token while there are no keys to check it with.
	errNoKeys = errors.New("no public keys yet")
)

// Keys are the public keys that verify user tokens: amp-api's or an identity
// provider's, in memory only. Each good key set fetched replaces them. A
// token's key is looked up in memory only, so an unknown kid never makes the
// service fetch.
type Keys struct {
	ready chan struct{}
	once  sync.Once

	mu   sync.RWMutex
	keys map[string]*rsa.PublicKey
	// checked is when the keys were last fetched good, or made before that.
	checked time.Time
}

// NewKeys holds no key until a good key set is fetched; until then their age
// counts from now.
func NewKeys() *Keys {
	return &Keys{ready: make(chan struct{}), checked: time.Now()}
}

// ParseKeys holds the keys of a JWK Set; it fails when the set holds no
// usable key.
func ParseKeys(set []byte) (*Keys, error) {
	keys, err := parseKeySet(set)
	if err != nil {
		return nil, err
	}
	k := NewKeys()
	k.set(keys, time.Now())
	return k, nil
}

// Ready is closed once the keys hold a good set.
func (k *Keys) Ready() <-chan struct{} { return k.ready }

// set makes keys the keys in use, good as of at.
func (k *Keys) set(keys map[string]*rsa.PublicKey, at time.Time) {
	k.mu.Lock()
	k.keys, k.checked = keys, at
	k.mu.Unlock()
	k.once.Do(func() { close(k.ready) })
}

// checkedAt is when the keys were last fetched good, or made before that.
func (k *Keys) checkedAt() time.Time {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.checked
}

// key is the public key with kid, from memory.
func (k *Keys) key(kid string) (*rsa.PublicKey, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	p, ok := k.keys[kid]
	return p, ok
}

// parseKeySet reads a JWK Set's RSA signing keys by kid.
func parseKeySet(b []byte) (map[string]*rsa.PublicKey, error) {
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			Use string `json:"use"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(b, &set); err != nil {
		return nil, errors.New("not a JWK Set")
	}
	out := map[string]*rsa.PublicKey{}
	for _, j := range set.Keys {
		if j.Kty != "RSA" || j.Kid == "" || (j.Use != "" && j.Use != "sig") {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(j.N)
		e, err2 := base64.RawURLEncoding.DecodeString(j.E)
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if pub.N.BitLen() < minKeyBits || pub.E < 3 {
			continue
		}
		out[j.Kid] = pub
	}
	if len(out) == 0 {
		return nil, errors.New("no RSA signing key of at least 2048 bits")
	}
	return out, nil
}

// UserTokens are the user tokens the routes accept: signed with one of Keys,
// by one of Issuers, for one of Audiences.
type UserTokens struct {
	Keys      *Keys
	Issuers   []string
	Audiences []string
}

// userClaims are the claims of a user token observability-query reads.
type userClaims struct {
	jwt.RegisteredClaims
	Scope string `json:"scope"`
	OrgID string `json:"ouId"`
}

// parser checks the header and signature; userClaims.valid checks the claims.
var parser = jwt.NewParser(jwt.WithValidMethods([]string{"RS256", "RS384", "RS512"}), jwt.WithoutClaimsValidation())

// tokenGrant is a good user token's organization, user and scopes.
type tokenGrant struct {
	OrgID  string
	User   string
	scopes []string
}

// has reports whether the token carries scope.
func (g tokenGrant) has(scope string) bool { return slices.Contains(g.scopes, scope) }

// grant checks a user token and returns what it grants. It fails with errPermission for a good token of no
// organization, with errNoKeys before the first keys arrive, and with errToken for any other.
func (u UserTokens) grant(raw string, now time.Time) (tokenGrant, error) {
	if raw == "" || len(raw) > maxTokenBytes {
		return tokenGrant{}, errToken
	}
	select {
	case <-u.Keys.Ready():
	default:
		return tokenGrant{}, errNoKeys
	}
	var c userClaims
	_, err := parser.ParseWithClaims(raw, &c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		pub, ok := u.Keys.key(kid)
		if !ok {
			return nil, errToken
		}
		return pub, nil
	})
	if err != nil || !u.valid(c, now) {
		return tokenGrant{}, errToken
	}
	if c.OrgID == "" {
		return tokenGrant{}, errPermission
	}
	return tokenGrant{OrgID: c.OrgID, User: c.Subject, scopes: strings.Fields(c.Scope)}, nil
}

// audienceAllowed matches aud, trimmed, exactly or by prefix to an entry ending in *, as the core does.
func audienceAllowed(allowed []string, aud string) bool {
	aud = strings.TrimSpace(aud)
	for _, a := range allowed {
		if prefix, ok := strings.CutSuffix(a, "*"); a == aud || ok && prefix != "" && strings.HasPrefix(aud, prefix) {
			return true
		}
	}
	return false
}

// valid checks the issuer, the audience, the expiry (no allowance), and that
// the token isn't from the future.
func (u UserTokens) valid(c userClaims, now time.Time) bool {
	soon := now.Add(issueSkew)
	switch {
	case !slices.Contains(u.Issuers, c.Issuer):
		return false
	case !slices.ContainsFunc(c.Audience, func(a string) bool { return audienceAllowed(u.Audiences, a) }):
		return false
	case c.ExpiresAt == nil || !now.Before(c.ExpiresAt.Time):
		return false
	case c.NotBefore != nil && c.NotBefore.After(soon), c.IssuedAt != nil && c.IssuedAt.After(soon):
		return false
	}
	return true
}
