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
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

var _ spankeyv1.GatewayIssuer = gatewayKeys{}

// gatewayKeys is the gateway keys capability: key requests, and the collector's address for gateways.
type gatewayKeys struct {
	keyRequests
	setup setupRoute
}

// GatewayEndpoint is the gateway address of the plane that serves the organization: its connected plane's, else the
// shared plane's setting, which may be ""; ErrNoPlane with neither.
func (g gatewayKeys) GatewayEndpoint(ctx context.Context, orgID string) (string, error) {
	setup, err := g.setup.of(ctx, orgID)
	switch {
	case err != nil:
		return "", err
	case setup.Plane == setupNone:
		return "", spankeyv1.ErrNoPlane
	}
	return setup.GatewayOTLPEndpoint, nil
}

// GatewayKey asks the gateway's plane for a gateway key on the channel and waits for it, as AgentKey does. The request's ID is the key's: the signer names its key pair after it, so a key nobody read can be cancelled.
func (k keyRequests) GatewayKey(ctx context.Context, req spankeyv1.GatewayKeyRequest) (spankeyv1.GatewayKey, error) {
	if !isUUID(req.OrgID) || !isUUID(req.GatewayID) {
		return spankeyv1.GatewayKey{}, fmt.Errorf("%w: a gateway key needs the organization's and the gateway's IDs", spankeyv1.ErrInvalid)
	}
	pair, err := obsproto.NewSealPair()
	if err != nil {
		return spankeyv1.GatewayKey{}, err
	}
	planeID, err := k.hub.planeFor(ctx, k.db(), req.OrgID)
	if err != nil {
		return spankeyv1.GatewayKey{}, err
	}
	if planeID == "" {
		return spankeyv1.GatewayKey{}, spankeyv1.ErrNoPlane
	}
	now := dbx.Now()
	row := keyRequest{ID: uuid.NewString(), OrgID: req.OrgID, PlaneID: planeID, CreatedAt: now}
	ask := obsproto.KeySign{Kind: obsproto.KeyKindGateway, OrgID: req.OrgID, GatewayID: req.GatewayID, SealKey: pair.Public()}
	if err := k.insert(ctx, row); err != nil {
		return spankeyv1.GatewayKey{}, err
	}
	if err := k.hub.queue(ctx, row.PlaneID, outbound{ID: row.ID, Kind: obsproto.KindKeySign, Body: ask, Expires: now.Add(k.wait)}); err != nil {
		k.drop(ctx, row.ID)
		return spankeyv1.GatewayKey{}, fmt.Errorf("asking the data plane: %w", err)
	}
	token, err := k.await(ctx, row.ID, pair)
	if err != nil {
		k.abandon(ctx, row, ask)
		return spankeyv1.GatewayKey{}, err
	}
	key, err := checkGatewayKey(token, row.ID, ask)
	if err != nil {
		k.log.ErrorContext(ctx, "observability: the data plane returned a gateway key that doesn't name the gateway",
			"request", row.ID, "org", ask.OrgID, "gateway", ask.GatewayID, "error", err)
		k.drop(ctx, row.ID)
		k.cancelUnread(ctx, row, ask)
		return spankeyv1.GatewayKey{}, errors.New("the data plane returned a key for another gateway")
	}
	k.drop(ctx, row.ID)
	// The plane an organization leaves may sign after cancelling its keys, so a key from a plane it left is cancelled.
	if on, err := k.hub.planeFor(ctx, k.db(), req.OrgID); err != nil || on != row.PlaneID {
		k.cancelUnread(ctx, row, ask)
		return spankeyv1.GatewayKey{}, cmp.Or(err, errors.New("the organization moved to another plane while its gateway key was made"))
	}
	k.log.InfoContext(ctx, "observability: made a gateway key", "key", key.ID, "org", ask.OrgID, "gateway", ask.GatewayID)
	return key, nil
}

// CancelGatewayKeys queues a key.cancel for the plane that serves the gateway's organization in tx, or on its own when tx is nil. It has no expiry: it waits until the plane confirms it. With no plane there is nothing to cancel: a plane the organization left was asked to cancel all its gateway keys when it left.
func (k keyRequests) CancelGatewayKeys(ctx context.Context, tx *gorm.DB, c spankeyv1.GatewayKeyCancel) error {
	if !isUUID(c.OrgID) || !isUUID(c.GatewayID) || (c.KeyID != "" && !isUUID(c.KeyID)) {
		return fmt.Errorf("%w: a cancel needs the organization's and the gateway's IDs, and a key's ID if it names one", spankeyv1.ErrInvalid)
	}
	db := tx
	if db == nil {
		db = k.db()
	}
	plane, err := k.hub.planeFor(ctx, db, c.OrgID)
	if err != nil || plane == "" {
		return err
	}
	return k.cancelOn(ctx, tx, plane, c)
}

// cancelOn queues c for plane in tx, or on its own when tx is nil.
func (k keyRequests) cancelOn(ctx context.Context, tx *gorm.DB, plane string, c spankeyv1.GatewayKeyCancel) error {
	var err error
	out := outbound{ID: uuid.NewString(), Kind: obsproto.KindKeyCancel, Body: obsproto.KeyCancel{OrgID: c.OrgID, GatewayID: c.GatewayID, KeyID: c.KeyID}}
	if tx == nil {
		err = k.hub.queue(ctx, plane, out)
	} else {
		err = k.hub.queueTx(ctx, tx, plane, out)
	}
	if err != nil {
		return fmt.Errorf("queuing the gateway key cancel: %w", err)
	}
	k.log.InfoContext(ctx, "observability: queued a gateway key cancel", "message", out.ID, "org", c.OrgID,
		"gateway", c.GatewayID, "key", c.KeyID)
	return nil
}

// abandon drops a gateway key request whose key nobody read. A plane that is connected may have the request and keep the key's public half, so the key is cancelled too; with the plane away nothing is left.
func (k keyRequests) abandon(ctx context.Context, row keyRequest, ask obsproto.KeySign) {
	k.drop(ctx, row.ID)
	seen, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// A failed read counts as connected.
	if connected, err := seenConnected(seen, k.hub.db(), row.PlaneID, dbx.Now()); connected || err != nil {
		k.cancelUnread(ctx, row, ask)
	}
}

// cancelUnread queues the cancel of a gateway key nobody read to the plane asked to sign it, even when the caller has gone.
func (k keyRequests) cancelUnread(ctx context.Context, row keyRequest, ask obsproto.KeySign) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := k.cancelOn(ctx, nil, row.PlaneID, spankeyv1.GatewayKeyCancel{OrgID: ask.OrgID, GatewayID: ask.GatewayID, KeyID: row.ID})
	if err != nil {
		k.log.ErrorContext(ctx, "observability: cancelling a gateway key nobody read failed; it can't be used, as its private half is gone",
			"request", row.ID, "error", err)
	}
}

// checkGatewayKey reads token, a key the data plane signed, and checks that it is a gateway key named after request id, for the gateway and organization ask names. The signature is the collector's to check.
func checkGatewayKey(token, id string, ask obsproto.KeySign) (spankeyv1.GatewayKey, error) {
	var c struct {
		jwt.RegisteredClaims
		OrgID string `json:"org_id"`
	}
	parsed, _, err := jwt.NewParser().ParseUnverified(token, &c)
	if err != nil {
		return spankeyv1.GatewayKey{}, errors.New("not a JWT")
	}
	if c.Issuer != obsproto.GatewayKeyIssuer || !slices.Equal(c.Audience, jwt.ClaimStrings{obsproto.GatewayKeyAudience}) ||
		c.Subject != ask.GatewayID || c.OrgID != ask.OrgID || c.ID != id || parsed.Header["kid"] != id ||
		c.IssuedAt == nil || c.ExpiresAt == nil {
		return spankeyv1.GatewayKey{}, errors.New("its claims don't match the request")
	}
	return spankeyv1.GatewayKey{ID: id, Token: token, IssuedAt: c.IssuedAt.Time}, nil
}
