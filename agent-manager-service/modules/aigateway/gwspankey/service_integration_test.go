//go:build integration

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
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// defaultOrg is a core whose default organization is the string.
type defaultOrg string

func (o defaultOrg) DefaultOrgID(context.Context) string { return string(o) }

// laterOrg is a core whose default organization is set later; it counts how often it is asked.
type laterOrg struct {
	org   atomic.Value
	asked atomic.Int32
}

func (o *laterOrg) DefaultOrgID(context.Context) string {
	o.asked.Add(1)
	org, _ := o.org.Load().(string)
	return org
}

// signedKey is a key the fake signed: its gateway and the public half it keeps until cancelled.
type signedKey struct {
	org, gateway string
	public       *ecdsa.PublicKey
}

// fakeIssuer stands in for the observability module and its data plane: it
// signs each gateway key with a key pair of its own and keeps the public half
// until a cancel names the key. With err set it signs nothing; with block set
// it waits for it. Endpoint is the collector's address for gateways.
type fakeIssuer struct {
	mu       sync.Mutex
	keys     map[string]signedKey
	requests []spankeyv1.GatewayKeyRequest
	cancels  []spankeyv1.GatewayKeyCancel
	inTx     []bool
	err      error
	nextID   string
	block    chan struct{}
	endpoint string
	// noPlane makes the fake answer as the module does for an organization no plane serves.
	noPlane bool
}

func newFakeIssuer() *fakeIssuer { return &fakeIssuer{keys: map[string]signedKey{}} }

func (f *fakeIssuer) GatewayKey(ctx context.Context, req spankeyv1.GatewayKeyRequest) (spankeyv1.GatewayKey, error) {
	f.mu.Lock()
	block := f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return spankeyv1.GatewayKey{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	if f.err != nil {
		return spankeyv1.GatewayKey{}, f.err
	}
	id := f.nextID
	if id == "" {
		id = uuid.NewString()
	}
	f.nextID = ""
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return spankeyv1.GatewayKey{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": obsproto.GatewayKeyIssuer, "aud": obsproto.GatewayKeyAudience, "sub": req.GatewayID, "org_id": req.OrgID,
		"jti": id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	tok.Header["kid"] = id
	signed, err := tok.SignedString(priv)
	if err != nil {
		return spankeyv1.GatewayKey{}, err
	}
	f.keys[id] = signedKey{org: req.OrgID, gateway: req.GatewayID, public: &priv.PublicKey}
	return spankeyv1.GatewayKey{ID: id, Token: signed, IssuedAt: now}, nil
}

// CancelGatewayKeys records the cancel and drops the public halves it names at once.
func (f *fakeIssuer) CancelGatewayKeys(_ context.Context, tx *gorm.DB, c spankeyv1.GatewayKeyCancel) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels = append(f.cancels, c)
	f.inTx = append(f.inTx, tx != nil)
	for id, k := range f.keys {
		if k.org == c.OrgID && k.gateway == c.GatewayID && (c.KeyID == "" || c.KeyID == id) {
			delete(f.keys, id)
		}
	}
	return nil
}

func (f *fakeIssuer) GatewayEndpoint(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noPlane {
		return "", spankeyv1.ErrNoPlane
	}
	return f.endpoint, nil
}

// verifies checks token as the collector's gateway port does, against the
// public halves the fake still keeps, and returns its claims.
func (f *fakeIssuer) verifies(token string) (jwt.MapClaims, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(token, claims, func(tok *jwt.Token) (any, error) {
		kid, _ := tok.Header["kid"].(string)
		k, ok := f.keys[kid]
		if !ok {
			return nil, errors.New("unknown kid")
		}
		return k.public, nil
	}, jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(obsproto.GatewayKeyIssuer), jwt.WithAudience(obsproto.GatewayKeyAudience))
	return claims, err == nil
}

// cancelsOf are the cancels the fake took for org.
func (f *fakeIssuer) cancelsOf(org string) []spankeyv1.GatewayKeyCancel {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []spankeyv1.GatewayKeyCancel
	for _, c := range f.cancels {
		if c.OrgID == org {
			out = append(out, c)
		}
	}
	return out
}

// lastCancelInTx says whether the latest cancel came with a transaction.
func (f *fakeIssuer) lastCancelInTx() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.inTx) > 0 && f.inTx[len(f.inTx)-1]
}

// asked is how many keys the fake was asked for.
func (f *fakeIssuer) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// set sets the error GatewayKey returns.
func (f *fakeIssuer) set(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// newService is a service for the registered gateway bundled, in a core whose
// default organization is org, with the observability module on as issuer, or
// off when issuer is nil.
func newService(t *testing.T, bundled gwconfig.DefaultGateway, org string, issuer *fakeIssuer) *Service {
	t.Helper()
	svc := NewService(db.GetDB(), gwconfig.Settings{DefaultGateway: bundled}, defaultOrg(org), slog.Default())
	svc.Use(func() (spankeyv1.GatewayIssuer, bool) {
		if issuer == nil {
			return nil, false
		}
		return issuer, true
	})
	return svc
}

// mode is file's permission bits.
func mode(t *testing.T, file string) os.FileMode {
	t.Helper()
	info, err := os.Stat(file)
	require.NoError(t, err)
	return info.Mode().Perm()
}

// listed are the IDs of the gateway's listed keys.
func listed(t *testing.T, svc *Service, org, gateway string) []string {
	t.Helper()
	keys, err := svc.List(context.Background(), org, gateway)
	require.NoError(t, err)
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, k.ID)
	}
	return ids
}

func TestMakeAsksForTheGatewaysKeyAndListsIt(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)

	made, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	claims, ok := issuer.verifies(made.Key)
	require.True(t, ok, "the key doesn't verify")
	assert.Equal(t, org, claims["org_id"])
	assert.Equal(t, gw.UUID.String(), claims["sub"])
	assert.Equal(t, []spankeyv1.GatewayKeyRequest{{OrgID: org, GatewayID: gw.UUID.String()}}, issuer.requests,
		"the organization and gateway come from the gateway's row")

	byName, err := svc.Make(ctx, org, gw.Name)
	require.NoError(t, err)
	keys, err := svc.List(ctx, org, gw.Name)
	require.NoError(t, err)
	require.Len(t, keys, 2)
	assert.ElementsMatch(t, []string{made.ID, byName.ID}, []string{keys[0].ID, keys[1].ID})
	for _, k := range keys {
		if k.ID == made.ID {
			assert.Equal(t, Key{ID: made.ID, OrgID: org, GatewayID: gw.UUID.String(), CreatedAt: made.CreatedAt},
				Key{ID: k.ID, OrgID: k.OrgID, GatewayID: k.GatewayID, CreatedAt: k.CreatedAt.UTC()})
		}
	}

	_, err = svc.Make(ctx, org, "no-such-gateway")
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

func TestAnotherOrganizationsGatewayGetsNoKeyAndNoCancel(t *testing.T) {
	ctx := context.Background()
	org, other := dbtest.Org(t, db.GetDB()), dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)
	made, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)

	_, err = svc.Make(ctx, other, gw.UUID.String())
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
	_, err = svc.List(ctx, other, gw.UUID.String())
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
	assert.ErrorIs(t, svc.Cancel(ctx, other, gw.UUID.String(), made.ID), gwerr.ErrGatewayNotFound)
	assert.Equal(t, 1, issuer.asked(), "no key was asked for another organization")
	assert.Empty(t, issuer.cancelsOf(org))
	assert.Empty(t, issuer.cancelsOf(other))
	_, ok := issuer.verifies(made.Key)
	assert.True(t, ok)
}

func TestCancelUnlistsTheKeyAndQueuesItsCancel(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	other := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)

	kept, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	gone, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)

	assert.ErrorIs(t, svc.Cancel(ctx, org, other.UUID.String(), gone.ID), ErrKeyNotFound, "another gateway's key")
	require.NoError(t, svc.Cancel(ctx, org, gw.Name, gone.ID))
	assert.Equal(t, []spankeyv1.GatewayKeyCancel{{OrgID: org, GatewayID: gw.UUID.String(), KeyID: gone.ID}}, issuer.cancelsOf(org))
	assert.True(t, issuer.lastCancelInTx(), "the cancel was queued outside the unlisting's transaction")
	assert.Equal(t, []string{kept.ID}, listed(t, svc, org, gw.UUID.String()))
	_, ok := issuer.verifies(gone.Key)
	assert.False(t, ok, "a cancelled key verifies")
	_, ok = issuer.verifies(kept.Key)
	assert.True(t, ok, "cancelling one key cancelled another")

	assert.ErrorIs(t, svc.Cancel(ctx, org, gw.UUID.String(), gone.ID), ErrKeyNotFound, "cancelled twice")
	assert.ErrorIs(t, svc.Cancel(ctx, org, gw.UUID.String(), "not-a-key-id"), ErrKeyNotFound, "not a key ID")
	for name, spelling := range map[string]string{
		"in braces": "{" + kept.ID + "}", "a URN": "urn:uuid:" + kept.ID,
		"without dashes": strings.ReplaceAll(kept.ID, "-", ""), "in capitals": strings.ToUpper(kept.ID),
	} {
		assert.ErrorIs(t, svc.Cancel(ctx, org, gw.UUID.String(), spelling), ErrKeyNotFound, name)
	}
	assert.Len(t, issuer.cancelsOf(org), 1)
	assert.Equal(t, []string{kept.ID}, listed(t, svc, org, gw.UUID.String()), "another spelling of a key ID cancelled it")
}

func TestWithObservabilityOffNoKeyIsMadeOrCancelled(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	made, err := newService(t, gwconfig.DefaultGateway{}, "", issuer).Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	keyFile := filepath.Join(t.TempDir(), "span-key")
	off := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org, nil)

	_, err = off.Make(ctx, org, gw.UUID.String())
	assert.ErrorIs(t, err, ErrObservabilityOff)
	assert.ErrorIs(t, off.Cancel(ctx, org, gw.UUID.String(), made.ID), ErrObservabilityOff)
	assert.Equal(t, []string{made.ID}, listed(t, off, org, gw.UUID.String()), "the list still answers")
	require.NoError(t, off.EnsureBundled(ctx))
	_, err = os.Stat(keyFile)
	assert.ErrorIs(t, err, fs.ErrNotExist, "no key file while observability is off")

	_, err = off.Make(ctx, org, "no-such-gateway")
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound, "an unknown gateway is not found first")
}

// TestDeletingTheGatewayCancelsAllItsKeys: a round after the gateway is
// deleted cancels all its keys, once, and keeps another gateway's.
func TestDeletingTheGatewayCancelsAllItsKeys(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	other := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)
	var tokens []string
	for range 2 {
		made, err := svc.Make(ctx, org, gw.UUID.String())
		require.NoError(t, err)
		tokens = append(tokens, made.Key)
	}
	kept, err := svc.Make(ctx, org, other.UUID.String())
	require.NoError(t, err)
	require.NoError(t, gwrepo.NewGatewayRepo(db.GetDB()).Delete(gw.UUID.String(), org))

	// Off, the keys stay listed until a cancel can be queued.
	require.NoError(t, newService(t, gwconfig.DefaultGateway{}, "", nil).CancelDeleted(ctx))
	var n int64
	require.NoError(t, db.GetDB().Model(&Key{}).Where("gateway_id = ?", gw.UUID.String()).Count(&n).Error)
	assert.EqualValues(t, 2, n)

	svc.every = 20 * time.Millisecond
	runCtx, cancel := context.WithCancel(ctx)
	require.NoError(t, svc.Start(runCtx))
	require.Eventually(t, func() bool { return len(issuer.cancelsOf(org)) > 0 }, 5*time.Second, 10*time.Millisecond,
		"a round cancels the deleted gateway's keys")
	time.Sleep(100 * time.Millisecond)
	cancel()
	require.NoError(t, svc.Stop())
	assert.Equal(t, []spankeyv1.GatewayKeyCancel{{OrgID: org, GatewayID: gw.UUID.String()}}, issuer.cancelsOf(org),
		"one cancel of all its keys, once")
	for _, token := range tokens {
		_, ok := issuer.verifies(token)
		assert.False(t, ok, "a deleted gateway's key verifies")
	}
	_, ok := issuer.verifies(kept.Key)
	assert.True(t, ok, "another gateway's key was cancelled")
	require.NoError(t, db.GetDB().Model(&Key{}).Where("gateway_id = ?", gw.UUID.String()).Count(&n).Error)
	assert.Zero(t, n)
}

func TestAKeyThatCannotBeListedIsCancelled(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)
	taken, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)

	issuer.nextID = taken.ID
	_, err = svc.Make(ctx, org, gw.UUID.String())
	require.Error(t, err)
	assert.Equal(t, []spankeyv1.GatewayKeyCancel{{OrgID: org, GatewayID: gw.UUID.String(), KeyID: taken.ID}}, issuer.cancelsOf(org))
}

func TestMakeFailsWhenTheDataPlaneDoesNotAnswer(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	issuer.set(spankeyv1.ErrNoAnswer)
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)

	_, err := svc.Make(ctx, org, gw.UUID.String())
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	assert.Empty(t, listed(t, svc, org, gw.UUID.String()))
}

// heldKey is the key ID of the gateway key in file, if it can be read and holds one.
func heldKey(file string) (string, bool) {
	kid, ok, err := fileKeyID(file)
	return kid, ok && err == nil
}

// heldToken is the gateway key in file.
func heldToken(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	return strings.TrimSpace(strings.TrimPrefix(string(data), HeaderPrefix))
}

func TestTheRegisteredGatewayGetsOneKeyKeptAcrossRestartsAndANewOneAfterACancel(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	bundled := gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}
	issuer := newFakeIssuer()
	svc := newService(t, bundled, org, issuer)

	require.NoError(t, svc.EnsureBundled(ctx))
	first, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(first), HeaderPrefix))
	require.Equal(t, 1, strings.Count(string(first), "\n"), "one line")
	firstID, ok := heldKey(keyFile)
	require.True(t, ok)
	_, ok = issuer.verifies(heldToken(t, keyFile))
	assert.True(t, ok, "the written key doesn't verify")
	assert.Equal(t, []string{firstID}, listed(t, svc, org, gw.UUID.String()))
	assert.Equal(t, os.FileMode(0o640), mode(t, keyFile), "the key is readable by its owner and group only")

	restarted := newService(t, bundled, org, issuer)
	require.NoError(t, restarted.EnsureBundled(ctx))
	again, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	assert.Equal(t, string(first), string(again), "a restart keeps the key")
	assert.Equal(t, 1, issuer.asked(), "no second key while the file's key is listed")

	require.NoError(t, svc.Cancel(ctx, org, gw.UUID.String(), firstID))
	require.NoError(t, restarted.EnsureBundled(ctx))
	secondID, ok := heldKey(keyFile)
	require.True(t, ok)
	assert.NotEqual(t, firstID, secondID, "a cancelled key is replaced")
	_, ok = issuer.verifies(heldToken(t, keyFile))
	assert.True(t, ok)
}

// TestTheRegisteredGatewayGetsItsKeySoonAfterTheDataPlaneAnswers: while the
// data plane doesn't answer, rounds come every retry instead of every round
// interval, so the key is written soon after it answers; then they come at
// the round interval again.
func TestTheRegisteredGatewayGetsItsKeySoonAfterTheDataPlaneAnswers(t *testing.T) {
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	core := &laterOrg{}
	core.org.Store(org)
	issuer := newFakeIssuer()
	issuer.set(spankeyv1.ErrNoAnswer)
	var logs syncBuffer
	svc := NewService(db.GetDB(), gwconfig.Settings{DefaultGateway: gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}},
		core, slog.New(slog.NewTextHandler(&logs, nil)))
	svc.Use(func() (spankeyv1.GatewayIssuer, bool) { return issuer, true })
	svc.every, svc.retry = time.Hour, 20*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = svc.Stop()
	})

	require.NoError(t, svc.Start(ctx))
	require.Eventually(t, func() bool { return issuer.asked() >= 3 }, 5*time.Second, 10*time.Millisecond, "rounds come every retry")
	_, err := os.Stat(keyFile)
	assert.ErrorIs(t, err, fs.ErrNotExist)
	assert.Equal(t, 1, strings.Count(logs.String(), "level=WARN"), "a data plane that doesn't answer is logged once:\n%s", logs.String())

	issuer.set(nil)
	require.Eventually(t, func() bool {
		_, ok := heldKey(keyFile)
		return ok
	}, 5*time.Second, 10*time.Millisecond, "a round soon after the data plane answers writes the key")
	_, ok := issuer.verifies(heldToken(t, keyFile))
	assert.True(t, ok)
	rounds, asked := core.asked.Load(), issuer.asked()
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, rounds, core.asked.Load(), "with the key written, the next round waits the round interval")
	assert.Equal(t, asked, issuer.asked(), "no second key while the file's key is listed")
}

func TestStartDoesNotWaitForTheDataPlane(t *testing.T) {
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	issuer.block = make(chan struct{})
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: filepath.Join(t.TempDir(), "span-key")}, org, issuer)
	ctx, cancel := context.WithCancel(context.Background())

	started := make(chan error, 1)
	go func() { started <- svc.Start(ctx) }()
	select {
	case err := <-started:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Start waited for the data plane")
	}
	cancel()
	require.NoError(t, svc.Stop())
}

func TestTheRegisteredGatewaysKeyIsSkippedWhenItsFolderIsMissing(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "missing", "span-key")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org, issuer)

	require.NoError(t, svc.EnsureBundled(ctx))
	_, err := os.Stat(keyFile)
	assert.True(t, os.IsNotExist(err))
	assert.Empty(t, listed(t, svc, org, gw.UUID.String()), "no key is made that could not be written")
	assert.Zero(t, issuer.asked())
}

func TestStartTriesTheRegisteredGatewaysKeyAgainUntilItIsMade(t *testing.T) {
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	core := &laterOrg{}
	issuer := newFakeIssuer()
	svc := NewService(db.GetDB(), gwconfig.Settings{DefaultGateway: gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}},
		core, slog.Default())
	svc.Use(func() (spankeyv1.GatewayIssuer, bool) { return issuer, true })
	svc.every = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = svc.Stop()
	})

	require.NoError(t, svc.Start(ctx))
	require.Eventually(t, func() bool { return core.asked.Load() >= 1 }, 5*time.Second, 10*time.Millisecond)
	_, err := os.Stat(keyFile)
	require.ErrorIs(t, err, fs.ErrNotExist, "the first try finds no registered gateway")

	core.org.Store(org)
	require.Eventually(t, func() bool {
		_, ok := heldKey(keyFile)
		return ok
	}, 5*time.Second, 10*time.Millisecond, "a later round makes the key")
	assert.Greater(t, core.asked.Load(), int32(1))
}

func TestStartReplacesACancelledKeyOnALaterRound(t *testing.T) {
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org, issuer)
	svc.every = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = svc.Stop()
	})

	require.NoError(t, svc.Start(ctx))
	require.Eventually(t, func() bool {
		_, ok := heldKey(keyFile)
		return ok
	}, 5*time.Second, 10*time.Millisecond, "the first round makes the key")
	first, _ := heldKey(keyFile)

	require.NoError(t, svc.Cancel(ctx, org, gw.UUID.String(), first))
	require.Eventually(t, func() bool {
		kid, ok := heldKey(keyFile)
		return ok && kid != first
	}, 5*time.Second, 10*time.Millisecond, "a later round writes a new key")
	second, _ := heldKey(keyFile)
	_, ok := issuer.verifies(heldToken(t, keyFile))
	assert.True(t, ok)
	assert.Equal(t, []string{second}, listed(t, svc, org, gw.UUID.String()))
}

// syncBuffer is a log buffer safe to write from the rounds while a test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func TestARegisteredGatewayThatIsGoneGetsNoKeyAndLogsNothing(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	core := &laterOrg{}
	core.org.Store(org)
	var logs syncBuffer
	issuer := newFakeIssuer()
	svc := NewService(db.GetDB(), gwconfig.Settings{DefaultGateway: gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}},
		core, slog.New(slog.NewTextHandler(&logs, nil)))
	svc.Use(func() (spankeyv1.GatewayIssuer, bool) { return issuer, true })
	require.NoError(t, svc.EnsureBundled(ctx))
	held, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	require.NoError(t, gwrepo.NewGatewayRepo(db.GetDB()).Delete(gw.UUID.String(), org))
	require.NoError(t, svc.CancelDeleted(ctx))
	logs.Reset()

	require.NoError(t, svc.EnsureBundled(ctx))
	svc.every = 20 * time.Millisecond
	runCtx, cancel := context.WithCancel(ctx)
	require.NoError(t, svc.Start(runCtx))
	asked := core.asked.Load()
	require.Eventually(t, func() bool { return core.asked.Load() >= asked+3 }, 5*time.Second, 10*time.Millisecond, "three more rounds")
	cancel()
	require.NoError(t, svc.Stop())

	again, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	assert.Equal(t, string(held), string(again), "no new key is written")
	var n int64
	require.NoError(t, db.GetDB().Model(&Key{}).Where("gateway_id = ?", gw.UUID.String()).Count(&n).Error)
	assert.Zero(t, n)
	assert.Equal(t, 1, issuer.asked())
	assert.Empty(t, logs.String())
}

func TestTheRegisteredGatewaysKeyIsNotMadeWhenItsFolderCannotBeChecked(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	notAFolder := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(notAFolder, nil, 0o600))
	keyFile := filepath.Join(notAFolder, "folder", "span-key")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org, issuer)

	err := svc.EnsureBundled(ctx)
	require.Error(t, err, "only a missing folder is skipped")
	assert.NotErrorIs(t, err, fs.ErrNotExist)
	assert.Empty(t, listed(t, svc, org, gw.UUID.String()))
	assert.Zero(t, issuer.asked())
}

func TestTheRegisteredGatewaysKeyFileIsNotReplacedWhenItCannotBeRead(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org, issuer)
	require.NoError(t, svc.EnsureBundled(ctx))
	// A link to itself in the key file's place: a file no one, root included, can read.
	require.NoError(t, os.Remove(keyFile))
	require.NoError(t, os.Symlink(filepath.Base(keyFile), keyFile))

	err := svc.EnsureBundled(ctx)
	require.Error(t, err, "only a missing key file is replaced")
	assert.NotErrorIs(t, err, fs.ErrNotExist)
	assert.Len(t, listed(t, svc, org, gw.UUID.String()), 1, "no other key is made")
	link, err := os.Readlink(keyFile)
	require.NoError(t, err)
	assert.Equal(t, filepath.Base(keyFile), link)
}

func TestAKeyTheRegisteredGatewayCouldNotBeGivenIsCancelled(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	// A name so long that the temporary file beside it cannot be made, so the key cannot be written.
	keyFile := filepath.Join(t.TempDir(), strings.Repeat("k", 250))
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org, issuer)

	require.Error(t, svc.EnsureBundled(ctx))
	assert.Empty(t, listed(t, svc, org, gw.UUID.String()))
	cancels := issuer.cancelsOf(org)
	require.Len(t, cancels, 1)
	assert.NotEmpty(t, cancels[0].KeyID)
}

// sentKeys are the gateway's listed keys marked sent.
func sentKeys(t *testing.T, org, gateway string) []string {
	t.Helper()
	var ids []string
	require.NoError(t, db.GetDB().Model(&Key{}).Where("org_id = ? AND gateway_id = ? AND sent = ?", org, gateway, true).
		Pluck("id", &ids).Error)
	return ids
}

func TestTheConnectionIsSentTheAddressAndANewKeyListedAsSent(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	issuer.endpoint = "http://otel-collector:4319"
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)
	own, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)

	target, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Equal(t, "http://otel-collector:4319", target.Endpoint)
	claims, ok := issuer.verifies(target.Key)
	require.True(t, ok, "the key doesn't verify")
	assert.Equal(t, org, claims["org_id"])
	assert.Equal(t, gw.UUID.String(), claims["sub"])
	assert.Empty(t, target.Replaces, "a key a user made is replaced")
	keys, err := svc.List(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	sent := map[string]bool{}
	for _, k := range keys {
		sent[k.ID] = k.Sent
	}
	assert.Equal(t, map[string]bool{own.ID: false, target.KeyID: true}, sent, "the list marks only the sent key")

	_, err = svc.ConnectionTarget(ctx, dbtest.Org(t, db.GetDB()), gw.UUID.String())
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound, "another organization's gateway")
	assert.Equal(t, 2, issuer.asked())
}

// A key made with the routes or for the registered gateway's file is never
// replaced by a sent key.
func TestASentKeyReplacesOnlySentKeys(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	issuer.endpoint = "http://otel-collector:4319"
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: filepath.Join(t.TempDir(), "span-key")}, org, issuer)
	_, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	require.NoError(t, svc.EnsureBundled(ctx))
	require.Len(t, listed(t, svc, org, gw.UUID.String()), 2)

	first, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Empty(t, first.Replaces)
	second, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Equal(t, []string{first.KeyID}, second.Replaces)
}

// With no address for gateways the connection gets the empty target, which
// has the gateway use its own settings, and no key is made.
func TestWithNoAddressForGatewaysTheConnectionGetsTheEmptyTarget(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)

	target, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Equal(t, Target{}, target)
	assert.Zero(t, issuer.asked())
	assert.Empty(t, listed(t, svc, org, gw.UUID.String()))
}

func TestWithNoPlaneTheConnectionIsToldTracingOffAndNoKeyIsAsked(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	issuer.endpoint, issuer.noPlane = "http://otel-collector:4319", true
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)

	target, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Equal(t, Target{}, target)
	assert.Zero(t, issuer.asked())
	assert.Empty(t, listed(t, svc, org, gw.UUID.String()))
}

func TestWithNoPlaneTheRegisteredGatewayGetsNoKey(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	issuer := newFakeIssuer()
	issuer.set(spankeyv1.ErrNoPlane)
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org, issuer)

	require.NoError(t, svc.EnsureBundled(ctx), "no plane is nothing to retry")
	assert.NoFileExists(t, keyFile)
	assert.Empty(t, listed(t, svc, org, gw.UUID.String()))
}

// TestAPlaneChangeDropsTheOrganizationsKeys: after an organization moves to another plane its keys leave the list,
// each gateway's with one cancel of all its keys on the plane that serves it now, and another organization's stay.
func TestAPlaneChangeDropsTheOrganizationsKeys(t *testing.T) {
	ctx := context.Background()
	org, other := dbtest.Org(t, db.GetDB()), dbtest.Org(t, db.GetDB())
	gw1, gw2 := gwtest.Gateway(t, db.GetDB(), org, "both"), gwtest.Gateway(t, db.GetDB(), org, "both")
	theirs := gwtest.Gateway(t, db.GetDB(), other, "both")
	issuer := newFakeIssuer()
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)
	for _, g := range []string{gw1.UUID.String(), gw1.UUID.String(), gw2.UUID.String()} {
		_, err := svc.Make(ctx, org, g)
		require.NoError(t, err)
	}
	kept, err := svc.Make(ctx, other, theirs.UUID.String())
	require.NoError(t, err)

	require.NoError(t, newService(t, gwconfig.DefaultGateway{}, "", nil).PlaneChanged(ctx, org), "with the module off nothing is done")
	assert.Len(t, listed(t, svc, org, gw1.UUID.String()), 2)

	require.NoError(t, svc.PlaneChanged(ctx, org))
	assert.Empty(t, listed(t, svc, org, gw1.UUID.String()))
	assert.Empty(t, listed(t, svc, org, gw2.UUID.String()))
	assert.ElementsMatch(t, []spankeyv1.GatewayKeyCancel{{OrgID: org, GatewayID: gw1.UUID.String()}, {OrgID: org, GatewayID: gw2.UUID.String()}},
		issuer.cancelsOf(org))
	assert.Equal(t, []string{kept.ID}, listed(t, svc, other, theirs.UUID.String()))
	assert.Empty(t, issuer.cancelsOf(other))
}

func TestWithObservabilityOffTheConnectionGetsTheEmptyTarget(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	off := newService(t, gwconfig.DefaultGateway{}, "", nil)

	target, err := off.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Equal(t, Target{}, target)
	assert.Empty(t, listed(t, off, org, gw.UUID.String()))
	require.NoError(t, off.Delivered(ctx, org, gw.UUID.String(), []string{"not-a-key-id"}))
	require.NoError(t, off.Undelivered(ctx, org, gw.UUID.String(), "not-a-key-id"))
}

func TestADeliveredKeyCancelsOnlyTheSentKeysItReplaces(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	other := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	issuer.endpoint = "http://otel-collector:4319"
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)

	own, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	first, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	second, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	another, err := svc.ConnectionTarget(ctx, org, other.UUID.String())
	require.NoError(t, err)

	require.NoError(t, svc.Delivered(ctx, org, gw.UUID.String(), second.Replaces))
	assert.Equal(t, []spankeyv1.GatewayKeyCancel{{OrgID: org, GatewayID: gw.UUID.String(), KeyID: first.KeyID}}, issuer.cancelsOf(org))
	assert.ElementsMatch(t, []string{own.ID, second.KeyID}, listed(t, svc, org, gw.UUID.String()))
	_, ok := issuer.verifies(first.Key)
	assert.False(t, ok, "the key sent before still verifies")
	for name, key := range map[string]string{"a key a user made": own.Key, "the delivered key": second.Key, "another gateway's sent key": another.Key} {
		_, ok := issuer.verifies(key)
		assert.True(t, ok, name)
	}
	require.NoError(t, svc.Delivered(ctx, org, gw.UUID.String(), second.Replaces))
	assert.Len(t, issuer.cancelsOf(org), 1, "delivered twice cancels nothing more")
}

// A Delivered that comes late, for a key made before the one the gateway
// already got, cancels nothing newer: a key made later is never among the
// keys an older one replaces.
func TestALateDeliveredForAnOlderKeyLeavesTheNewerOne(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	issuer.endpoint = "http://otel-collector:4319"
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)
	gone, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	stale, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	live, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)

	require.NoError(t, svc.Delivered(ctx, org, gw.UUID.String(), live.Replaces))
	require.NoError(t, svc.Delivered(ctx, org, gw.UUID.String(), stale.Replaces))
	assert.ElementsMatch(t, []spankeyv1.GatewayKeyCancel{
		{OrgID: org, GatewayID: gw.UUID.String(), KeyID: gone.KeyID},
		{OrgID: org, GatewayID: gw.UUID.String(), KeyID: stale.KeyID},
	}, issuer.cancelsOf(org))
	assert.Equal(t, []string{live.KeyID}, listed(t, svc, org, gw.UUID.String()))
	_, ok := issuer.verifies(live.Key)
	assert.True(t, ok, "a late Delivered for an older key cancelled the live one")

	require.NoError(t, svc.Delivered(ctx, org, gw.UUID.String(), []string{"not-a-key-id", live.KeyID + "x"}))
	assert.Len(t, issuer.cancelsOf(org), 2, "a Delivered naming no listed key cancels nothing")
}

func TestAnUndeliveredKeyIsCancelled(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	issuer.endpoint = "http://otel-collector:4319"
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)
	kept, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	lost, err := svc.ConnectionTarget(ctx, org, gw.UUID.String())
	require.NoError(t, err)

	require.NoError(t, svc.Undelivered(ctx, org, gw.UUID.String(), lost.KeyID))
	assert.Equal(t, []spankeyv1.GatewayKeyCancel{{OrgID: org, GatewayID: gw.UUID.String(), KeyID: lost.KeyID}}, issuer.cancelsOf(org))
	assert.Equal(t, []string{kept.KeyID}, listed(t, svc, org, gw.UUID.String()))
	require.NoError(t, svc.Undelivered(ctx, org, gw.UUID.String(), lost.KeyID))
	assert.Len(t, issuer.cancelsOf(org), 1, "cancelled twice")
}

// changes records each change told, and whether it came in a transaction.
type changes struct {
	mu  sync.Mutex
	got []string
	err error
}

func (c *changes) tell(_ context.Context, tx *gorm.DB, gatewayID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	how := "after"
	if tx != nil {
		how = "in tx"
	}
	c.got = append(c.got, how+" "+gatewayID)
	return c.err
}

// Only cancelling a key sent over the gateway's connection is told to it,
// in the cancel's transaction; making or cancelling another key is not.
func TestCancellingASentKeyTellsTheGatewaysConnection(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	issuer := newFakeIssuer()
	issuer.endpoint = "http://otel-collector:4319"
	svc := newService(t, gwconfig.DefaultGateway{}, "", issuer)
	told := &changes{}
	svc.UseChanged(told.tell)
	id := gw.UUID.String()

	made, err := svc.Make(ctx, org, gw.Name)
	require.NoError(t, err)
	require.NoError(t, svc.Cancel(ctx, org, id, made.ID))
	sent, err := svc.ConnectionTarget(ctx, org, id)
	require.NoError(t, err)
	require.NoError(t, svc.Delivered(ctx, org, id, sent.Replaces))
	lost, err := svc.ConnectionTarget(ctx, org, id)
	require.NoError(t, err)
	require.NoError(t, svc.Undelivered(ctx, org, id, lost.KeyID))
	assert.Empty(t, told.got, "a key a user made, or a sent key amp-api itself cancelled, was told")

	require.NoError(t, svc.Cancel(ctx, org, id, sent.KeyID))
	assert.Equal(t, []string{"in tx " + id}, told.got)

	kept, err := svc.ConnectionTarget(ctx, org, id)
	require.NoError(t, err)
	told.err = errors.New("the event table is gone")
	assert.Error(t, svc.Cancel(ctx, org, id, kept.KeyID))
	assert.True(t, issuer.lastCancelInTx(), "the cancel was queued outside the transaction that was undone")
	assert.Equal(t, []string{kept.KeyID}, listed(t, svc, org, id), "a cancel whose change wasn't told was kept")
}
