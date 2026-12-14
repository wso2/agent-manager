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
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/gatewaykeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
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

// newService is a service in a core whose default organization is org.
func newService(t *testing.T, bundled gwconfig.DefaultGateway, org string) *Service {
	t.Helper()
	return NewService(db.GetDB(), gwconfig.Settings{DefaultGateway: bundled}, defaultOrg(org), slog.Default())
}

// listedKids are the key IDs of the public keys svc lists.
func listedKids(t *testing.T, svc *Service) []string {
	t.Helper()
	keys, err := svc.PublicKeys(context.Background())
	require.NoError(t, err)
	kids := make([]string, 0, len(keys))
	for _, k := range keys {
		kids = append(kids, k.Kid)
	}
	return kids
}

// mode is file's permission bits.
func mode(t *testing.T, file string) os.FileMode {
	t.Helper()
	info, err := os.Stat(file)
	require.NoError(t, err)
	return info.Mode().Perm()
}

// storedKey is the stored public half of the key id.
func storedKey(t *testing.T, id string) Key {
	t.Helper()
	var k Key
	require.NoError(t, db.GetDB().Where("id = ?", id).First(&k).Error)
	return k
}

func TestMakeStoresThePublicKeyAndListsIt(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	svc := newService(t, gwconfig.DefaultGateway{}, "")

	made, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	claims := verify(t, made.Key, storedKey(t, made.ID))
	assert.Equal(t, org, claims["org_id"])
	assert.Equal(t, gw.UUID.String(), claims["sub"])
	assert.Contains(t, listedKids(t, svc), made.ID)

	keys, err := svc.List(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	require.Len(t, keys, 1)
	assert.Equal(t, made.ID, keys[0].ID)
}

func TestMakeRefusesAGatewayOfAnotherOrganization(t *testing.T) {
	ctx := context.Background()
	gw := gwtest.Gateway(t, db.GetDB(), dbtest.Org(t, db.GetDB()), "both")
	svc := newService(t, gwconfig.DefaultGateway{}, "")

	_, err := svc.Make(ctx, dbtest.Org(t, db.GetDB()), gw.UUID.String())
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

func TestCancelRemovesTheKeyFromThePublicKeys(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	other := gwtest.Gateway(t, db.GetDB(), org, "both")
	svc := newService(t, gwconfig.DefaultGateway{}, "")

	kept, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	gone, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)

	assert.ErrorIs(t, svc.Cancel(ctx, org, other.UUID.String(), gone.ID), ErrKeyNotFound, "another gateway's key")
	require.NoError(t, svc.Cancel(ctx, org, gw.UUID.String(), gone.ID))
	kids := listedKids(t, svc)
	assert.NotContains(t, kids, gone.ID)
	assert.Contains(t, kids, kept.ID)
	assert.ErrorIs(t, svc.Cancel(ctx, org, gw.UUID.String(), gone.ID), ErrKeyNotFound, "cancelled twice")
	assert.ErrorIs(t, svc.Cancel(ctx, org, gw.UUID.String(), "not-a-key-id"), ErrKeyNotFound, "not a key ID")
}

func TestKeysNameTheGatewayByIDOrName(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	svc := newService(t, gwconfig.DefaultGateway{}, "")

	made, err := svc.Make(ctx, org, gw.Name)
	require.NoError(t, err)
	keys, err := svc.List(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	require.Len(t, keys, 1)
	assert.Equal(t, gw.UUID.String(), keys[0].GatewayID)
	require.NoError(t, svc.Cancel(ctx, org, gw.Name, made.ID))
	assert.NotContains(t, listedKids(t, svc), made.ID)

	_, err = svc.Make(ctx, org, "no-such-gateway")
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

func TestDeletingTheGatewayRemovesItsKeys(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	svc := newService(t, gwconfig.DefaultGateway{}, "")
	made, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)

	require.NoError(t, gwrepo.NewGatewayRepo(db.GetDB()).Delete(gw.UUID.String(), org))
	assert.NotContains(t, listedKids(t, svc), made.ID)
	var n int64
	require.NoError(t, db.GetDB().Model(&Key{}).Where("gateway_id = ?", gw.UUID.String()).Count(&n).Error)
	assert.Zero(t, n)
}

func TestPublicKeysListEveryOrganizationsKeysAsJWKs(t *testing.T) {
	ctx := context.Background()
	svc := newService(t, gwconfig.DefaultGateway{}, "")
	var made []Made
	for range 2 {
		org := dbtest.Org(t, db.GetDB())
		m, err := svc.Make(ctx, org, gwtest.Gateway(t, db.GetDB(), org, "both").UUID.String())
		require.NoError(t, err)
		made = append(made, m)
	}

	keys, err := svc.PublicKeys(ctx)
	require.NoError(t, err)
	for _, m := range made {
		i := slices.IndexFunc(keys, func(k gatewaykeyv1.JWK) bool { return k.Kid == m.ID })
		require.GreaterOrEqual(t, i, 0, "both organizations' keys are listed")
		k := keys[i]
		assert.Equal(t, []string{"RSA", "sig", "RS256"}, []string{k.Kty, k.Use, k.Alg})
		pub := storedKey(t, m.ID)
		verify(t, m.Key, pub)
		assert.Contains(t, pub.PublicKey, k.N, "the stored public key")
	}
}

func TestPublicKeysSkipAStoredKeyThatIsNoJWKAndListNoneWithoutKeys(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	var logs bytes.Buffer
	svc := NewService(db.GetDB(), gwconfig.Settings{}, defaultOrg(""), slog.New(slog.NewTextHandler(&logs, nil)))
	good, err := svc.Make(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	bad := Key{ID: uuid.NewString(), OrgID: org, GatewayID: gw.UUID.String(), PublicKey: "not a JWK", CreatedAt: time.Now().UTC()}
	require.NoError(t, db.GetDB().Create(&bad).Error)

	kids := listedKids(t, svc)
	assert.Contains(t, kids, good.ID)
	assert.NotContains(t, kids, bad.ID)
	assert.Contains(t, logs.String(), bad.ID, "the skipped key is named")

	require.NoError(t, db.GetDB().Where("1 = 1").Delete(&Key{}).Error)
	keys, err := svc.PublicKeys(ctx)
	require.NoError(t, err)
	assert.NotNil(t, keys)
	assert.Empty(t, keys)
}

func TestTheRegisteredGatewayGetsOneKeyKeptAcrossRestartsAndANewOneAfterACancel(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	bundled := gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}
	svc := newService(t, bundled, org)

	require.NoError(t, svc.EnsureBundled(ctx))
	first, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(first), HeaderPrefix))
	require.Equal(t, 1, strings.Count(string(first), "\n"), "one line")
	firstID, ok := heldKey(keyFile)
	require.True(t, ok)
	verify(t, strings.TrimSpace(strings.TrimPrefix(string(first), HeaderPrefix)), storedKey(t, firstID))
	assert.Contains(t, listedKids(t, svc), firstID)
	assert.Equal(t, os.FileMode(0o640), mode(t, keyFile), "the key is readable by its owner and group only")

	restarted := newService(t, bundled, org)
	require.NoError(t, restarted.EnsureBundled(ctx))
	again, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	assert.Equal(t, string(first), string(again), "a restart keeps the key")

	require.NoError(t, svc.Cancel(ctx, org, gw.UUID.String(), firstID))
	require.NoError(t, restarted.EnsureBundled(ctx))
	secondID, ok := heldKey(keyFile)
	require.True(t, ok)
	assert.NotEqual(t, firstID, secondID, "a cancelled key is replaced on the next start")
}

func TestTheRegisteredGatewaysKeyIsSkippedWhenItsFolderIsMissing(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "missing", "span-key")
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org)

	require.NoError(t, svc.EnsureBundled(ctx))
	_, err := os.Stat(keyFile)
	assert.True(t, os.IsNotExist(err))
	keys, err := svc.List(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Empty(t, keys, "no key is made that could not be written")
}

func TestStartTriesTheRegisteredGatewaysKeyAgainUntilItIsMade(t *testing.T) {
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	core := &laterOrg{}
	svc := NewService(db.GetDB(), gwconfig.Settings{
		DefaultGateway: gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile},
	}, core, slog.Default())
	svc.every = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = svc.Stop()
	})

	require.NoError(t, svc.Start(ctx))
	_, err := os.Stat(keyFile)
	require.ErrorIs(t, err, fs.ErrNotExist, "the first try finds no registered gateway")

	core.org.Store(org)
	require.Eventually(t, func() bool {
		_, ok := heldKey(keyFile)
		return ok
	}, 5*time.Second, 10*time.Millisecond, "a later tick makes the key")
	assert.Greater(t, core.asked.Load(), int32(1))
}

func TestStartReplacesACancelledKeyOnALaterTick(t *testing.T) {
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org)
	svc.every = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = svc.Stop()
	})

	require.NoError(t, svc.Start(ctx))
	first, ok := heldKey(keyFile)
	require.True(t, ok, "the first try makes the key")

	require.NoError(t, svc.Cancel(ctx, org, gw.UUID.String(), first))
	require.Eventually(t, func() bool {
		kid, ok := heldKey(keyFile)
		return ok && kid != first
	}, 5*time.Second, 10*time.Millisecond, "a later tick writes a new key")
	second, _ := heldKey(keyFile)
	data, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	verify(t, strings.TrimSpace(strings.TrimPrefix(string(data), HeaderPrefix)), storedKey(t, second))
	kids := listedKids(t, svc)
	assert.Contains(t, kids, second)
	assert.NotContains(t, kids, first)
}

func TestARegisteredGatewayThatIsGoneGetsNoKeyAndLogsNothing(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	core := &laterOrg{}
	core.org.Store(org)
	var logs bytes.Buffer
	svc := NewService(db.GetDB(), gwconfig.Settings{
		DefaultGateway: gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile},
	}, core, slog.New(slog.NewTextHandler(&logs, nil)))
	require.NoError(t, svc.EnsureBundled(ctx))
	held, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	require.NoError(t, gwrepo.NewGatewayRepo(db.GetDB()).Delete(gw.UUID.String(), org))
	logs.Reset()

	require.NoError(t, svc.EnsureBundled(ctx))
	svc.every = 20 * time.Millisecond
	runCtx, cancel := context.WithCancel(ctx)
	require.NoError(t, svc.Start(runCtx))
	asked := core.asked.Load()
	require.Eventually(t, func() bool { return core.asked.Load() >= asked+3 }, 5*time.Second, 10*time.Millisecond, "three more ticks")
	cancel()
	require.NoError(t, svc.Stop())

	again, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	assert.Equal(t, string(held), string(again), "no new key is written")
	var n int64
	require.NoError(t, db.GetDB().Model(&Key{}).Where("gateway_id = ?", gw.UUID.String()).Count(&n).Error)
	assert.Zero(t, n)
	assert.Empty(t, logs.String())
}

func TestTheRegisteredGatewaysKeyIsNotMadeWhenItsFolderCannotBeChecked(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	notAFolder := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(notAFolder, nil, 0o600))
	keyFile := filepath.Join(notAFolder, "folder", "span-key")
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org)

	err := svc.EnsureBundled(ctx)
	require.Error(t, err, "only a missing folder is skipped")
	assert.NotErrorIs(t, err, fs.ErrNotExist)
	keys, err := svc.List(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Empty(t, keys)
}

func TestTheRegisteredGatewaysKeyFileIsNotReplacedWhenItCannotBeRead(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	keyFile := filepath.Join(t.TempDir(), "span-key")
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org)
	require.NoError(t, svc.EnsureBundled(ctx))
	// A link to itself in the key file's place: a file no one, root included, can read.
	require.NoError(t, os.Remove(keyFile))
	require.NoError(t, os.Symlink(filepath.Base(keyFile), keyFile))

	err := svc.EnsureBundled(ctx)
	require.Error(t, err, "only a missing key file is replaced")
	assert.NotErrorIs(t, err, fs.ErrNotExist)
	keys, err := svc.List(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Len(t, keys, 1, "no other key is made")
	link, err := os.Readlink(keyFile)
	require.NoError(t, err)
	assert.Equal(t, filepath.Base(keyFile), link)
}

func TestAKeyTheRegisteredGatewayCouldNotBeGivenIsNotKept(t *testing.T) {
	ctx := context.Background()
	org := dbtest.Org(t, db.GetDB())
	gw := gwtest.Gateway(t, db.GetDB(), org, "both")
	// A name so long that the temporary file beside it cannot be made, so the key cannot be written.
	keyFile := filepath.Join(t.TempDir(), strings.Repeat("k", 250))
	svc := newService(t, gwconfig.DefaultGateway{Name: gw.Name, SpanKeyFile: keyFile}, org)

	require.Error(t, svc.EnsureBundled(ctx))
	keys, err := svc.List(ctx, org, gw.UUID.String())
	require.NoError(t, err)
	assert.Empty(t, keys)
}

// heldKey is the key ID of the gateway key in file, if it can be read and holds one.
func heldKey(file string) (string, bool) {
	kid, ok, err := fileKeyID(file)
	return kid, ok && err == nil
}
