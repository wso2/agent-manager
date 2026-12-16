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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// gatewayKeysTable holds the gateway keys' public halves in the plane's own database.
const gatewayKeysTable = "mod_observability_gateway_keys"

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

// gatewayKeyRow is a gateway key's public half as stored, the JWK as JSON.
type gatewayKeyRow struct {
	ID        string    `gorm:"column:id;primaryKey"`
	OrgID     string    `gorm:"column:org_id"`
	GatewayID string    `gorm:"column:gateway_id"`
	CreatedAt time.Time `gorm:"column:created_at"`
	PublicKey string    `gorm:"column:public_key"`
}

func (gatewayKeyRow) TableName() string { return gatewayKeysTable }

// newP256Key makes a P-256 key pair.
func newP256Key() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// isCanonicalUUID reports whether id is a UUID in its canonical form.
func isCanonicalUUID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

// canonicalUUID is id in its canonical form, or false when it is no UUID.
func canonicalUUID(id string) (string, bool) {
	u, err := uuid.Parse(id)
	return u.String(), err == nil
}

// SignGatewayKey makes a key pair for one gateway key, signs the key with it,
// saves its public half and drops the private half. An ID signed before is
// refused, so the first key signed for it is the one that verifies.
func (s *Signer) SignGatewayKey(ctx context.Context, k GatewayKey) (string, error) {
	org, orgOK := canonicalUUID(k.OrgID)
	gateway, gatewayOK := canonicalUUID(k.GatewayID)
	if !isCanonicalUUID(k.ID) || !orgOK || !gatewayOK {
		return "", errors.New("a gateway key needs its ID, organization and gateway, each a UUID")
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
	b, err := json.Marshal(j)
	if err != nil {
		return "", err
	}
	row := gatewayKeyRow{ID: k.ID, OrgID: org, GatewayID: gateway, CreatedAt: now, PublicKey: string(b)}
	res := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if res.Error != nil {
		return "", fmt.Errorf("saving a gateway key's public half: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return "", fmt.Errorf("gateway key %s was signed before", k.ID)
	}
	return signed, nil
}

// gatewayKeys are the stored public halves, oldest first.
func (s *Signer) gatewayKeys(ctx context.Context) ([]publicJWK, error) {
	var rows []gatewayKeyRow
	if err := s.db.WithContext(ctx).Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading the gateway keys: %w", err)
	}
	out := make([]publicJWK, 0, len(rows))
	for _, r := range rows {
		var j publicJWK
		if err := json.Unmarshal([]byte(r.PublicKey), &j); err != nil {
			return nil, fmt.Errorf("reading gateway key %s: %w", r.ID, err)
		}
		out = append(out, j)
	}
	return out, nil
}

// CancelGatewayKeys removes the public halves of a gateway's keys, or only
// keyID's when it is set, or every gateway key of the organization when
// neither the gateway nor a key is named, so they no longer verify; it
// returns how many.
func (s *Signer) CancelGatewayKeys(ctx context.Context, orgID, gatewayID, keyID string) (int, error) {
	if orgID == "" || (gatewayID == "" && keyID != "") {
		return 0, errors.New("a gateway key cancel needs the organization, and the gateway of a key it names")
	}
	org, orgOK := canonicalUUID(orgID)
	gateway, gatewayOK := canonicalUUID(gatewayID)
	// Only UUIDs are stored, so anything else names no key.
	if !orgOK || (gatewayID != "" && !gatewayOK) || (keyID != "" && !isCanonicalUUID(keyID)) {
		return 0, nil
	}
	q := s.db.WithContext(ctx).Where("org_id = ?", org)
	if gatewayID != "" {
		q = q.Where("gateway_id = ?", gateway)
	}
	if keyID != "" {
		q = q.Where("id = ?", keyID)
	}
	res := q.Delete(&gatewayKeyRow{})
	if res.Error != nil {
		return 0, fmt.Errorf("removing gateway keys: %w", res.Error)
	}
	return int(res.RowsAffected), nil
}
