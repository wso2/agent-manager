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
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// maxTokenBytes caps a bearer token.
const maxTokenBytes = 8 << 10

// minKeyBits is the smallest RSA key the keys file may hold.
const minKeyBits = 2048

// notBeforeSkew is how far ahead of this host's clock a token's nbf may be,
// for a core whose clock runs ahead. Expiry has no allowance.
const notBeforeSkew = time.Minute

// errToken refuses a token; callers learn nothing more.
var errToken = errors.New("invalid token")

// Keys are the public keys in the keys file the key refresher writes, read
// at start and again when the file changes. A token's key is looked up in
// memory only, so an unknown kid never makes the service read or fetch.
type Keys struct {
	path string
	log  *slog.Logger

	mu    sync.RWMutex
	keys  map[string]*rsa.PublicKey
	stamp fileStamp
}

// fileStamp tells when the keys file changed.
type fileStamp struct {
	mod  time.Time
	size int64
}

// LoadKeys reads the keys file at path; it fails when the file is missing or
// holds no usable key.
func LoadKeys(path string, log *slog.Logger) (*Keys, error) {
	k := &Keys{path: path, log: log}
	if err := k.load(); err != nil {
		return nil, err
	}
	return k, nil
}

// load reads the keys file and replaces the keys only if it holds a good set.
func (k *Keys) load() error {
	info, err := os.Stat(k.path)
	if err != nil {
		return fmt.Errorf("keys file: %w", err)
	}
	b, err := os.ReadFile(k.path)
	if err != nil {
		return fmt.Errorf("keys file: %w", err)
	}
	keys, err := parseKeySet(b)
	if err != nil {
		return fmt.Errorf("keys file %s: %w", k.path, err)
	}
	k.mu.Lock()
	k.keys, k.stamp = keys, fileStamp{mod: info.ModTime(), size: info.Size()}
	k.mu.Unlock()
	return nil
}

// Watch re-reads the keys file every interval when it changed, until ctx
// ends. A file that can't be read or holds no good key set keeps the last
// good keys, and is logged once per change.
func (k *Keys) Watch(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	var failed fileStamp
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		info, err := os.Stat(k.path)
		if err != nil {
			continue
		}
		stamp := fileStamp{mod: info.ModTime(), size: info.Size()}
		k.mu.RLock()
		same := stamp == k.stamp
		k.mu.RUnlock()
		if same || stamp == failed {
			continue
		}
		if err := k.load(); err != nil {
			failed = stamp
			k.log.Warn("observability-query: kept the last good keys", "error", err)
		}
	}
}

// modTime is when the keys file in use was written.
func (k *Keys) modTime() time.Time {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.stamp.mod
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

// tokenClaims are a workload token's claims, as the core signs them.
type tokenClaims struct {
	jwt.RegisteredClaims
	Module   string            `json:"mod"`
	Name     string            `json:"wl,omitempty"`
	Instance string            `json:"inst,omitempty"`
	OrgID    string            `json:"org_id,omitempty"`
	Scope    string            `json:"scope"`
	Extra    map[string]string `json:"ext,omitempty"`
}

// parser checks the header and signature; Keys.verify checks the claims.
var parser = jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}), jwt.WithoutClaimsValidation())

// verify checks a read token and returns the scope it reads and the
// principal it was minted for: signed with a key in the keys file, the core's
// workload token for this module, unexpired, with traces.read, minted for a
// user rather than a workload, and naming an organization, project and agent.
func (k *Keys) verify(raw string, now time.Time) (store.Scope, string, error) {
	if raw == "" || len(raw) > maxTokenBytes {
		return store.Scope{}, "", errToken
	}
	var c tokenClaims
	_, err := parser.ParseWithClaims(raw, &c, func(t *jwt.Token) (any, error) {
		if typ, _ := t.Header["typ"].(string); typ != obsproto.TokenType {
			return nil, errToken
		}
		kid, _ := t.Header["kid"].(string)
		pub, ok := k.key(kid)
		if !ok {
			return nil, errToken
		}
		return pub, nil
	})
	if err != nil || !c.valid(now) {
		return store.Scope{}, "", errToken
	}
	e := c.Extra
	s := store.Scope{
		OrgID: c.OrgID, ProjectID: e[obsproto.ClaimProjectID], AgentID: e[obsproto.ClaimAgentID],
		EnvironmentID: e[obsproto.ClaimEnvironmentID],
		Names: store.Names{
			Org: e[obsproto.ClaimOrg], Project: e[obsproto.ClaimProject], Agent: e[obsproto.ClaimAgent],
			Environment: e[obsproto.ClaimEnvironment],
		},
	}
	if s.OrgID == "" || s.ProjectID == "" || s.AgentID == "" || s.Names.Org == "" || s.Names.Project == "" ||
		s.Names.Agent == "" || (s.EnvironmentID == "") != (s.Names.Environment == "") {
		return store.Scope{}, "", errToken
	}
	return s, obsproto.UserPrincipal(c.Subject), nil
}

// valid checks the claims the parser leaves: issuer, audience, expiry (no
// allowance), not-before, module, scope, and a user's subject.
func (c *tokenClaims) valid(now time.Time) bool {
	switch {
	case c.Issuer != obsproto.TokenIssuer, !slices.Contains(c.Audience, obsproto.TokenAudience):
		return false
	case c.ExpiresAt == nil || !now.Before(c.ExpiresAt.Time):
		return false
	case c.NotBefore != nil && c.NotBefore.After(now.Add(notBeforeSkew)):
		return false
	case c.Module != obsproto.Module, !slices.Contains(strings.Fields(c.Scope), obsproto.ScopeTracesRead):
		return false
	case c.Name != "" || c.Instance != "", !obsproto.IsUserSubject(c.Subject):
		return false
	}
	return true
}
