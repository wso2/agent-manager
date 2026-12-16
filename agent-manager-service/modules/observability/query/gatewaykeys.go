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
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// gatewayKeysDir is the folder, beside the signing key, that holds the
// gateway keys' public halves, one file each.
const gatewayKeysDir = "gateway-keys"

// gatewayKeyLifetime is how long a gateway key is valid: it never runs out in
// practice, and is cancelled by removing its public half.
const gatewayKeyLifetime = 100 * 365 * 24 * time.Hour

// GatewayKey names a gateway key: its ID, which is its kid and jti, and its
// gateway's organization and ID.
type GatewayKey struct {
	ID        string
	OrgID     string
	GatewayID string
}

// gatewayKeyFile is a gateway key's public half as stored.
type gatewayKeyFile struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"orgId"`
	GatewayID string    `json:"gatewayId"`
	CreatedAt time.Time `json:"createdAt"`
	Key       publicJWK `json:"jwk"`
}

// newP256Key makes a P-256 key pair.
func newP256Key() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// isUUID reports whether id is a UUID in its canonical form, so it is safe
// as a file name.
func isUUID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

// SignGatewayKey makes a key pair for one gateway key, signs the key with it,
// saves its public half and drops the private half. Signing the same ID again
// replaces the public half.
func (s *Signer) SignGatewayKey(k GatewayKey) (string, error) {
	if !isUUID(k.ID) || k.OrgID == "" || k.GatewayID == "" {
		return "", errors.New("a gateway key needs its ID, organization and gateway")
	}
	priv, err := s.newKey()
	if err != nil {
		return "", fmt.Errorf("making a gateway key pair: %w", err)
	}
	now := s.now().UTC().Truncate(time.Second)
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": obsproto.GatewayKeyIssuer, "aud": obsproto.GatewayKeyAudience,
		"sub": k.GatewayID, "org_id": k.OrgID, "jti": k.ID,
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(gatewayKeyLifetime).Unix(),
	})
	tok.Header["kid"] = k.ID
	signed, err := tok.SignedString(priv)
	if err != nil {
		return "", fmt.Errorf("signing a gateway key: %w", err)
	}
	j, err := jwkOf(&priv.PublicKey)
	if err != nil {
		return "", err
	}
	j.Kid, j.Use, j.Alg = k.ID, "sig", "ES256"
	file := gatewayKeyFile{ID: k.ID, OrgID: k.OrgID, GatewayID: k.GatewayID, CreatedAt: now, Key: j}
	if err := s.saveGatewayKey(file); err != nil {
		return "", fmt.Errorf("saving a gateway key's public half: %w", err)
	}
	return signed, nil
}

// saveGatewayKey writes a public half to its file.
func (s *Signer) saveGatewayKey(f gatewayKeyFile) error {
	if err := os.MkdirAll(s.gatewayDir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return replaceFile(filepath.Join(s.gatewayDir, f.ID+".json"), b)
}

// replaceFile writes data to path through a temporary file, readable by its owner only, so no reader sees half a
// file.
func replaceFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// gatewayKeys reads the saved public halves; a file that can't be read as
// one is skipped, so it never stops the keys URL serving the others.
func (s *Signer) gatewayKeys() ([]gatewayKeyFile, error) {
	entries, err := os.ReadDir(s.gatewayDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []gatewayKeyFile
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		if f, ok := s.gatewayKey(id); ok {
			out = append(out, f)
		}
	}
	return out, nil
}

// gatewayKey reads the public half saved for id, if there is one that can be
// read as one.
func (s *Signer) gatewayKey(id string) (gatewayKeyFile, bool) {
	if !isUUID(id) {
		return gatewayKeyFile{}, false
	}
	b, err := os.ReadFile(filepath.Join(s.gatewayDir, id+".json"))
	if err != nil {
		return gatewayKeyFile{}, false
	}
	var f gatewayKeyFile
	if json.Unmarshal(b, &f) != nil || f.ID != id || f.Key.Kid != id {
		return gatewayKeyFile{}, false
	}
	return f, true
}

// CancelGatewayKeys removes the public halves of a gateway's keys, or only
// keyID's when it is set, or every gateway key of the organization when
// neither the gateway nor a key is named, so they no longer verify; it
// returns how many.
func (s *Signer) CancelGatewayKeys(orgID, gatewayID, keyID string) (int, error) {
	if orgID == "" || (gatewayID == "" && keyID != "") {
		return 0, errors.New("a gateway key cancel needs the organization, and the gateway of a key it names")
	}
	var keys []gatewayKeyFile
	if keyID != "" {
		if k, ok := s.gatewayKey(keyID); ok {
			keys = append(keys, k)
		}
	} else {
		var err error
		if keys, err = s.gatewayKeys(); err != nil {
			return 0, err
		}
	}
	n := 0
	for _, k := range keys {
		if k.OrgID != orgID || (gatewayID != "" && k.GatewayID != gatewayID) {
			continue
		}
		err := os.Remove(filepath.Join(s.gatewayDir, k.ID+".json"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return n, err
		}
		n++
	}
	return n, nil
}
