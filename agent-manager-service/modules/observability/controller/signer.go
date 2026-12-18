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

package controller

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// signingKeyPEM is the PEM block type of the private key file.
const signingKeyPEM = "PRIVATE KEY"

// Signer signs span keys with observability-controller's own key pair, whose
// private half never leaves its file and this process, and gateway keys each
// with a key pair of its own, whose private half is dropped once signed. It
// serves the public halves at the keys URL. Gateway keys' public halves are in
// the plane's own database, so every copy on it serves and cancels the same.
type Signer struct {
	key    *ecdsa.PrivateKey
	kid    string
	db     *gorm.DB
	newKey func() (*ecdsa.PrivateKey, error)
	module moduleState
	now    func() time.Time
}

// LoadSigner reads the private key at path, or, when there is none, makes a
// P-256 key pair and saves the private key there, mode 0600. A file others
// may read, or its group may change, is refused; its group may read it, as
// with a Kubernetes Secret every copy of observability-controller mounts.
// Gateway keys' public halves are kept in db, the plane's own database.
func LoadSigner(path string, db *gorm.DB) (*Signer, error) {
	key, err := readSigningKey(path)
	if errors.Is(err, fs.ErrNotExist) {
		key, err = createSigningKey(path)
	}
	if err != nil {
		return nil, err
	}
	kid, err := thumbprint(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	return &Signer{
		key: key, kid: kid, db: db, newKey: newP256Key, now: time.Now,
	}, nil
}

// RefuseWhileOff makes the keys URL serve no key while module is off.
func (s *Signer) RefuseWhileOff(module moduleState) *Signer {
	s.module = module
	return s
}

// readSigningKey reads a PKCS #8 P-256 private key from path. Errors never
// hold the key.
func readSigningKey(path string) (*ecdsa.PrivateKey, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o037 != 0 {
		return nil, fmt.Errorf("the signing key file %s may be read by others or changed by its group: make it mode 0600, or 0440", path)
	}
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(b)
	if block == nil || block.Type != signingKeyPEM {
		return nil, fmt.Errorf("the signing key file %s is not a PEM private key", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the signing key file %s is not a PKCS #8 private key", path)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("the signing key file %s is not a P-256 key", path)
	}
	return key, nil
}

// createSigningKey makes a key pair and links its file into place, so two
// instances starting together keep one key: the second reads the first's.
func createSigningKey(path string) (*ecdsa.PrivateKey, error) {
	key, err := newP256Key()
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return nil, fmt.Errorf("saving the signing key: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = tmp.Chmod(0o600)
	if err == nil {
		err = pem.Encode(tmp, &pem.Block{Type: signingKeyPEM, Bytes: der})
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("saving the signing key: %w", err)
	}
	if err := os.Link(tmp.Name(), path); errors.Is(err, fs.ErrExist) {
		return readSigningKey(path)
	} else if err != nil {
		return nil, fmt.Errorf("saving the signing key: %w", err)
	}
	return key, nil
}

// publicJWK is a P-256 public key as a JWK.
type publicJWK struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	Kid string `json:"kid,omitempty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// jwkOf is pub as a JWK, without its kid.
func jwkOf(pub *ecdsa.PublicKey) (publicJWK, error) {
	p, err := pub.ECDH()
	if err != nil {
		return publicJWK{}, err
	}
	// The uncompressed point: 0x04, then X and Y, 32 bytes each.
	b := p.Bytes()
	b64 := base64.RawURLEncoding.EncodeToString
	return publicJWK{Kty: "EC", Crv: "P-256", X: b64(b[1:33]), Y: b64(b[33:])}, nil
}

// thumbprint is pub's JWK thumbprint (RFC 7638), its kid.
func thumbprint(pub *ecdsa.PublicKey) (string, error) {
	j, err := jwkOf(pub)
	if err != nil {
		return "", err
	}
	// The required members only, in lexical order.
	b, err := json.Marshal(struct {
		Crv string `json:"crv"`
		Kty string `json:"kty"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}{j.Crv, j.Kty, j.X, j.Y})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// KeySet is the public keys as a JWK Set: the signer's key and each gateway
// key's, or none while the module is off.
func (s *Signer) KeySet(ctx context.Context) ([]byte, error) {
	return s.keySet(ctx, true)
}

// keySet is KeySet, with the gateway keys only when withGateways is set.
func (s *Signer) keySet(ctx context.Context, withGateways bool) ([]byte, error) {
	set := struct {
		Keys []publicJWK `json:"keys"`
	}{Keys: []publicJWK{}}
	if s.module == nil || !s.module.Off() {
		j, err := jwkOf(&s.key.PublicKey)
		if err != nil {
			return nil, err
		}
		j.Kid, j.Use, j.Alg = s.kid, "sig", "ES256"
		set.Keys = append(set.Keys, j)
		if withGateways {
			gateways, err := s.gatewayKeys(ctx)
			if err != nil {
				return nil, err
			}
			set.Keys = append(set.Keys, gateways...)
		}
	}
	return json.Marshal(set)
}

// serveKeys serves GET /keys, the keys URL, to anyone. While the gateway keys
// can't be read it serves the signer's key alone, so agents' spans are still
// taken.
func (s *Signer) serveKeys(log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := s.KeySet(r.Context())
		if err != nil {
			log.Warn("observability-controller: the keys URL serves no gateway key", "error", err)
			b, err = s.keySet(r.Context(), false)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "the public keys could not be written")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	}
}

// AgentKey are what an agent's span key names: its organization, project,
// agent and environment, by ID and by name, as the core's agent key does.
type AgentKey struct {
	OrgID         string
	ProjectID     string
	AgentID       string
	EnvironmentID string
	Organization  string
	Project       string
	Agent         string
}

// agentKeyClaims are an agent span key's claims, which the collector labels
// spans with.
type agentKeyClaims struct {
	jwt.RegisteredClaims
	AgentUID       string `json:"agent_uid"`
	EnvironmentUID string `json:"environment_uid"`
	ProjectUID     string `json:"project_uid,omitempty"`
	OrgID          string `json:"org_id"`
	Organization   string `json:"organization,omitempty"`
	Project        string `json:"project,omitempty"`
	Agent          string `json:"agent,omitempty"`
}

// errLifetime refuses a lifetime that isn't positive or is over the cap.
var errLifetime = errors.New("a span key's lifetime must be positive and at most 10 years")

// SignAgentKey signs a span key for one agent that lives for lifetime.
func (s *Signer) SignAgentKey(k AgentKey, lifetime time.Duration) (string, error) {
	if lifetime <= 0 || lifetime > obsproto.MaxKeyLifetime {
		return "", errLifetime
	}
	if k.OrgID == "" || k.ProjectID == "" || k.AgentID == "" || k.EnvironmentID == "" || k.Agent == "" {
		return "", errors.New("a span key needs the organization, project, agent and environment")
	}
	now := s.now()
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, agentKeyClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: obsproto.KeyIssuer, Subject: k.Agent, ID: uuid.NewString(),
			Audience: jwt.ClaimStrings{obsproto.AgentKeyAudience},
			IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(lifetime)),
		},
		AgentUID: k.AgentID, EnvironmentUID: k.EnvironmentID, ProjectUID: k.ProjectID, OrgID: k.OrgID,
		Organization: k.Organization, Project: k.Project, Agent: k.Agent,
	})
	tok.Header["kid"] = s.kid
	return tok.SignedString(s.key)
}
