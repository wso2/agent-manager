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

package observability

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// cancelSlotTries is how many random slots a cancel tries before it fails.
const cancelSlotTries = 10

// gatewayKeys is the gateway keys capability: key requests, and the
// collector's address for gateways.
type gatewayKeys struct {
	keyRequests
	endpoint string
}

// GatewayEndpoint is the organization's own plane's gateway address when it
// connected one, else the module's gateway-otlp-endpoint setting.
func (g gatewayKeys) GatewayEndpoint(ctx context.Context, orgID string) (string, error) {
	row, err := findPlane(ctx, g.db(), orgID)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return g.endpoint, nil
	case err != nil:
		return "", fmt.Errorf("reading the organization's plane: %w", err)
	}
	return row.GatewayOTLPEndpoint, nil
}

// GatewayKey writes a gateway key request for the gateway and waits for its
// key, as AgentKey does. The request's ID is the key's: the signer names its
// key pair after it, so a key nobody read can be cancelled.
func (k keyRequests) GatewayKey(ctx context.Context, req spankeyv1.GatewayKeyRequest) (spankeyv1.GatewayKey, error) {
	orgID, ok := orgKey(req.OrgID)
	if !ok || !isUUID(req.GatewayID) {
		return spankeyv1.GatewayKey{}, fmt.Errorf("%w: a gateway key needs the organization's and the gateway's IDs", spankeyv1.ErrInvalid)
	}
	pair, err := obsproto.NewSealPair()
	if err != nil {
		return spankeyv1.GatewayKey{}, err
	}
	row := keyRequest{
		ID: uuid.NewString(), Kind: obsproto.KeyKindGateway, OrgID: orgID, GatewayID: nullID(req.GatewayID),
		SealKey: pair.Public(), CreatedAt: dbx.Now(),
	}
	if err := k.insert(ctx, row); err != nil {
		return spankeyv1.GatewayKey{}, err
	}
	token, err := k.await(ctx, row.ID, pair)
	if err != nil {
		k.abandon(ctx, row)
		return spankeyv1.GatewayKey{}, err
	}
	key, err := checkGatewayKey(token, row)
	if err != nil {
		k.log.ErrorContext(ctx, "observability: the data plane returned a gateway key that doesn't name the gateway",
			"request", row.ID, "org", row.OrgID, "gateway", row.GatewayID, "error", err)
		k.abandon(ctx, row)
		return spankeyv1.GatewayKey{}, errors.New("the data plane returned a key for another gateway")
	}
	k.drop(ctx, row.ID)
	k.log.InfoContext(ctx, "observability: made a gateway key", "key", key.ID, "org", row.OrgID, "gateway", row.GatewayID)
	return key, nil
}

// CancelGatewayKeys queues the cancel as a key request in tx, or on its own
// when tx is nil.
func (k keyRequests) CancelGatewayKeys(ctx context.Context, tx *gorm.DB, c spankeyv1.GatewayKeyCancel) error {
	orgID, ok := orgKey(c.OrgID)
	if !ok || !isUUID(c.GatewayID) || (c.KeyID != "" && !isUUID(c.KeyID)) {
		return fmt.Errorf("%w: a cancel needs the organization's and the gateway's IDs, and a key's ID if it names one", spankeyv1.ErrInvalid)
	}
	if tx == nil {
		tx = k.db()
	}
	row := keyRequest{
		ID: uuid.NewString(), Kind: obsproto.KeyKindGatewayCancel, OrgID: orgID,
		GatewayID: nullID(c.GatewayID), KeyID: nullID(c.KeyID), CreatedAt: dbx.Now(),
	}
	if err := insertCancel(tx.WithContext(ctx), row); err != nil {
		return err
	}
	k.log.InfoContext(ctx, "observability: queued a gateway key cancel", "request", row.ID, "org", orgID,
		"gateway", c.GatewayID, "key", c.KeyID)
	return nil
}

// insertCancel writes a cancel into a random free slot of its organization
// above the waiting requests' slots: cancels are not capped.
func insertCancel(db *gorm.DB, row keyRequest) error {
	for range cancelSlotTries {
		row.Slot = maxWaitingKeyRequests + rand.IntN(1<<30)
		inserted, err := dbx.InsertIfAbsent(db, &row)
		if err != nil {
			return fmt.Errorf("writing the gateway key cancel: %w", err)
		}
		if inserted {
			return nil
		}
	}
	return errors.New("writing the gateway key cancel: no free slot")
}

// abandon drops a gateway key request whose key nobody will read. Once it was
// leased, the data plane may keep the key's public half, so the key is
// cancelled with it, in one transaction.
func (k keyRequests) abandon(ctx context.Context, row keyRequest) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	db := k.db().WithContext(ctx)
	res := db.Where("id = ? AND claimed_by IS NULL", row.ID).Delete(&keyRequest{})
	if res.Error == nil && res.RowsAffected == 1 {
		return
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ?", row.ID).Delete(&keyRequest{}).Error; err != nil {
			return err
		}
		return k.CancelGatewayKeys(ctx, tx, spankeyv1.GatewayKeyCancel{OrgID: row.OrgID, GatewayID: string(row.GatewayID), KeyID: row.ID})
	})
	if err != nil {
		k.log.ErrorContext(ctx, "observability: cancelling a gateway key nobody read failed; it can't be used, as its private half is gone",
			"request", row.ID, "error", err)
	}
}

// checkGatewayKey reads token, a key the data plane signed, and checks that
// it is a gateway key named after the request, for its gateway and
// organization. The signature is the collector's to check.
func checkGatewayKey(token string, row keyRequest) (spankeyv1.GatewayKey, error) {
	var c struct {
		jwt.RegisteredClaims
		OrgID string `json:"org_id"`
	}
	parsed, _, err := jwt.NewParser().ParseUnverified(token, &c)
	if err != nil {
		return spankeyv1.GatewayKey{}, errors.New("not a JWT")
	}
	if c.Issuer != obsproto.GatewayKeyIssuer || !slices.Equal(c.Audience, jwt.ClaimStrings{obsproto.GatewayKeyAudience}) ||
		c.Subject != string(row.GatewayID) || c.OrgID != row.OrgID || c.ID != row.ID || parsed.Header["kid"] != row.ID ||
		c.IssuedAt == nil || c.ExpiresAt == nil {
		return spankeyv1.GatewayKey{}, errors.New("its claims don't match the request")
	}
	return spankeyv1.GatewayKey{ID: row.ID, Token: token, IssuedAt: c.IssuedAt.Time}, nil
}
