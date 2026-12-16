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

package gwsvc

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// gatewayWithDelivery is a gateway repository holding one gateway, gw-1, with the given secret delivery.
func gatewayWithDelivery(delivery string) *gwrepomocks.GatewayRepositoryMock {
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) {
			return &gwmodels.Gateway{OUID: "ou-1", Properties: map[string]interface{}{gwmodels.SecretDeliveryProperty: delivery}}, nil
		},
	}
	repo.WithContextFunc = func(context.Context) gwrepo.GatewayRepository { return repo }
	return repo
}

// secretFixture is a gateway, gw-1 in ou-1, with one deployed A2A agent whose upstream auth is the secret at ref.
type secretFixture struct {
	svc     *GatewayInternalAPIService
	secrets *gwtest.Secrets
	ref     string
}

func newSecretFixture(t *testing.T, delivery string) secretFixture {
	t.Helper()
	secrets := gwtest.NewSecrets()
	ref := "a2a-proxies/1/upstream-auth"
	require.NoError(t, secrets.Put(context.Background(), "ou-1", ref, "s3cret"))
	in := proxiedA2AInput()
	in.UpstreamAuth.SecretRef = &ref
	stored, err := generateA2AAgentDeploymentYAML(in)
	require.NoError(t, err)

	deploymentID := uuid.New()
	artifact := gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: uuid.MustParse(testArtifactID), Kind: gwmodels.KindAgent}
	repo := &gwrepomocks.DeploymentRepositoryMock{
		GetPullableFunc: func(context.Context, string, uuid.UUID, string) (*gwmodels.Deployment, error) {
			return &gwmodels.Deployment{Content: []byte(stored)}, nil
		},
		ListForGatewaySyncFunc: func(_ context.Context, ouID, gatewayID string) ([]gwmodels.GatewaySyncRow, error) {
			if ouID != "ou-1" || gatewayID != "gw-1" {
				return []gwmodels.GatewaySyncRow{}, nil
			}
			return []gwmodels.GatewaySyncRow{
				{ArtifactRef: artifact, DeploymentID: deploymentID.String(), State: gwmodels.GatewaySyncStateDeployed},
				// An undeployed artifact's secrets are not offered.
				{ArtifactRef: artifact, DeploymentID: uuid.NewString(), State: gwmodels.GatewaySyncStateUndeployed},
			}, nil
		},
		ListContentForGatewayFunc: func(_ context.Context, _, _ string, ids []uuid.UUID) ([]gwmodels.GatewayDeploymentContent, error) {
			assert.Equal(t, []uuid.UUID{deploymentID}, ids)
			return []gwmodels.GatewayDeploymentContent{
				{ArtifactRef: artifact, DeploymentID: deploymentID, Content: []byte(stored)},
			}, nil
		},
	}
	svc := NewGatewayInternalAPIService(nil, nil, nil, repo, nil, gatewayWithDelivery(delivery), nil, secrets, gatewayKinds())
	return secretFixture{svc: svc, secrets: secrets, ref: ref}
}

func TestGatewayWithoutDeliverySettingUsesReferences(t *testing.T) {
	for _, properties := range []map[string]interface{}{nil, {}, {"region": "eu"}} {
		f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
		repo := gatewayWithDelivery(gwmodels.SecretDeliveryReference)
		repo.GetByUUIDFunc = func(string) (*gwmodels.Gateway, error) {
			return &gwmodels.Gateway{OUID: "ou-1", Properties: properties}, nil
		}
		f.svc.gatewayRepo = repo
		ctx := t.Context()
		got, err := f.svc.GetActiveAgentDeploymentByGateway(ctx, testArtifactID, "ou-1", "gw-1")
		require.NoError(t, err)
		listed, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.Nil(t, listed[0].Value)
		assert.NotContains(t, got[testArtifactID], "s3cret")
		assert.Contains(t, got[testArtifactID], secretPlaceholder(listed[0].Handle))
		value, err := f.svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", listed[0].Handle)
		require.NoError(t, err)
		assert.Equal(t, "s3cret", value)
	}
}

func TestReferenceDeliverySendsAPlaceholderTheGatewayCanFetch(t *testing.T) {
	f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
	ctx := context.Background()

	got, err := f.svc.GetActiveAgentDeploymentByGateway(ctx, testArtifactID, "ou-1", "gw-1")
	require.NoError(t, err)
	assert.NotContains(t, got[testArtifactID], "s3cret")

	listed, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", true)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Contains(t, got[testArtifactID], secretPlaceholder(listed[0].Handle))
	assert.Equal(t, "ACTIVE", listed[0].Status)
	require.NotNil(t, listed[0].Value)
	assert.Equal(t, "s3cret", *listed[0].Value)

	value, err := f.svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", listed[0].Handle)
	require.NoError(t, err)
	assert.Equal(t, "s3cret", value)
}

func TestGatewaySecretsListsNoValuesUnlessAsked(t *testing.T) {
	f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
	listed, err := f.svc.ListGatewaySecrets(context.Background(), "ou-1", "gw-1", false)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Nil(t, listed[0].Value)
	assert.NotEmpty(t, listed[0].Hash)
}

// A gateway gets only the secrets its own deployed artifacts name: another gateway's or organization's handle is
// not found, even when the handle is right.
func TestGatewaySecretValueIsScopedToTheGateway(t *testing.T) {
	f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
	ctx := context.Background()
	listed, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	handle := listed[0].Handle

	_, err = f.svc.GetGatewaySecretValue(ctx, "ou-1", "gw-2", handle)
	assert.ErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
	_, err = f.svc.GetGatewaySecretValue(ctx, "ou-2", "gw-1", handle)
	assert.ErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
	_, err = f.svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", "acp-unknown")
	assert.ErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
}

func TestInlineDeliveryOffersNoSecrets(t *testing.T) {
	f := newSecretFixture(t, gwmodels.SecretDeliveryInline)
	ctx := context.Background()

	got, err := f.svc.GetActiveAgentDeploymentByGateway(ctx, testArtifactID, "ou-1", "gw-1")
	require.NoError(t, err)
	assert.Contains(t, got[testArtifactID], "s3cret")

	listed, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", true)
	require.NoError(t, err)
	assert.Empty(t, listed)
	_, err = f.secrets.Get(ctx, "ou-1", gatewaySecretHandleKeyPath)
	assert.ErrorIs(t, err, modkit.ErrNotFound, "an inline gateway needs no handle key")
	handle, _ := gatewaySecretHandle(make([]byte, gatewaySecretHandleKeyBytes), f.ref, "s3cret")
	_, err = f.svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", handle)
	assert.ErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
}

// The gateway never refetches a handle it holds, so a new value must get a new handle; the old handle is then gone.
func TestRotatedSecretGetsANewHandle(t *testing.T) {
	f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
	ctx := context.Background()
	before, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)

	require.NoError(t, f.secrets.Put(ctx, "ou-1", f.ref, "r0tated"))
	after, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)
	require.Len(t, after, 1)
	assert.NotEqual(t, before[0].Handle, after[0].Handle)
	assert.NotEqual(t, before[0].Hash, after[0].Hash)

	_, err = f.svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", before[0].Handle)
	assert.ErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
	value, err := f.svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", after[0].Handle)
	require.NoError(t, err)
	assert.Equal(t, "r0tated", value)
}

func TestGatewaySecretHandleIsSafeForTheGateway(t *testing.T) {
	key := make([]byte, gatewaySecretHandleKeyBytes)
	handle, hash := gatewaySecretHandle(key, "mcp-proxies/x/endpoints/y/upstream-auth", "v")
	// The gateway puts the handle in a URL path and matches it with [^"\\]+.
	assert.Regexp(t, `^acp-[0-9a-f]{24}-[0-9a-f]{16}$`, handle)
	assert.Len(t, hash, 64)
	assert.NotContains(t, handle, "v")
}

// The handle is keyed: without the organization's key, it can't be recomputed from a guessed value.
func TestGatewaySecretHandleDependsOnTheKey(t *testing.T) {
	path := "llm-providers/x/upstream-auth"
	keyA := make([]byte, gatewaySecretHandleKeyBytes)
	keyB := make([]byte, gatewaySecretHandleKeyBytes)
	keyB[0] = 1
	handleA, hashA := gatewaySecretHandle(keyA, path, "v")
	handleB, hashB := gatewaySecretHandle(keyB, path, "v")
	assert.NotEqual(t, handleA, handleB)
	assert.NotEqual(t, hashA, hashB)
	again, _ := gatewaySecretHandle(keyA, path, "v")
	assert.Equal(t, handleA, again)
}

// The organization's handle key is created once, in its secret store, and reused.
func TestGatewaySecretHandleKeyIsCreatedOnceAndKept(t *testing.T) {
	f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
	ctx := context.Background()
	first, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)
	stored, err := f.secrets.Get(ctx, "ou-1", gatewaySecretHandleKeyPath)
	require.NoError(t, err)
	assert.Len(t, stored, 2*gatewaySecretHandleKeyBytes)

	second, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)
	assert.Equal(t, first[0].Handle, second[0].Handle)
	kept, err := f.secrets.Get(ctx, "ou-1", gatewaySecretHandleKeyPath)
	require.NoError(t, err)
	assert.Equal(t, stored, kept)
}

func TestMalformedGatewaySecretHandleKeyIsRefused(t *testing.T) {
	f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
	ctx := context.Background()
	require.NoError(t, f.secrets.Put(ctx, "ou-1", gatewaySecretHandleKeyPath, "not-hex"))
	_, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	assert.ErrorContains(t, err, "malformed")
}

func TestValidateSecretDeliveryProperty(t *testing.T) {
	assert.NoError(t, validateSecretDeliveryProperty(nil))
	assert.NoError(t, validateSecretDeliveryProperty(map[string]interface{}{"other": 1}))
	assert.NoError(t, validateSecretDeliveryProperty(map[string]interface{}{"secretDelivery": "inline"}))
	assert.NoError(t, validateSecretDeliveryProperty(map[string]interface{}{"secretDelivery": "reference"}))
	assert.Error(t, validateSecretDeliveryProperty(map[string]interface{}{"secretDelivery": "vault"}))
	assert.Error(t, validateSecretDeliveryProperty(map[string]interface{}{"secretDelivery": true}))
}

// trackedSecrets is a secret store that counts reads per path and fails reads of the paths in failing.
type trackedSecrets struct {
	*gwtest.Secrets
	reads   map[string]int
	failing map[string]error
}

func (s *trackedSecrets) Get(ctx context.Context, orgID, path string) (string, error) {
	s.reads[path]++
	if err := s.failing[path]; err != nil {
		return "", err
	}
	return s.Secrets.Get(ctx, orgID, path)
}

func (s *trackedSecrets) In(*gorm.DB) modkit.Secrets { return s }

// newMultiSecretFixture is gw-1 in ou-1 taking secrets by reference, with one deployed A2A agent per ref. Only the
// refs in stored have a secret; the others name one that was removed after the agent was deployed.
func newMultiSecretFixture(t *testing.T, refs []string, stored map[string]string) (*GatewayInternalAPIService, *trackedSecrets) {
	t.Helper()
	secrets := &trackedSecrets{Secrets: gwtest.NewSecrets(), reads: map[string]int{}, failing: map[string]error{}}
	for ref, value := range stored {
		require.NoError(t, secrets.Put(context.Background(), "ou-1", ref, value))
	}
	var rows []gwmodels.GatewaySyncRow
	var contents []gwmodels.GatewayDeploymentContent
	for _, ref := range refs {
		in := proxiedA2AInput()
		in.UpstreamAuth.SecretRef = &ref
		yaml, err := generateA2AAgentDeploymentYAML(in)
		require.NoError(t, err)
		artifact := gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: uuid.New(), Kind: gwmodels.KindAgent}
		id := uuid.New()
		rows = append(rows, gwmodels.GatewaySyncRow{ArtifactRef: artifact, DeploymentID: id.String(), State: gwmodels.GatewaySyncStateDeployed})
		contents = append(contents, gwmodels.GatewayDeploymentContent{ArtifactRef: artifact, DeploymentID: id, Content: []byte(yaml)})
	}
	repo := &gwrepomocks.DeploymentRepositoryMock{
		ListForGatewaySyncFunc: func(context.Context, string, string) ([]gwmodels.GatewaySyncRow, error) {
			return rows, nil
		},
		ListContentForGatewayFunc: func(context.Context, string, string, []uuid.UUID) ([]gwmodels.GatewayDeploymentContent, error) {
			return contents, nil
		},
	}
	svc := NewGatewayInternalAPIService(nil, nil, nil, repo, nil, gatewayWithDelivery(gwmodels.SecretDeliveryReference), nil, secrets, gatewayKinds())
	return svc, secrets
}

// handleFor is the handle the gateway is sent for ref's stored version. A ref the store does not hold gets a handle of
// a version it never had.
func handleFor(t *testing.T, secrets *trackedSecrets, ref string) string {
	t.Helper()
	ctx := context.Background()
	stored, err := secrets.Secrets.Get(ctx, "ou-1", gatewaySecretHandleKeyPath)
	require.NoError(t, err)
	key, err := hex.DecodeString(stored)
	require.NoError(t, err)
	version, err := secrets.Secrets.Version(ctx, "ou-1", ref)
	if errors.Is(err, modkit.ErrNotFound) {
		version = "never-stored"
	} else {
		require.NoError(t, err)
	}
	handle, _ := gatewaySecretHandle(key, ref, version)
	return handle
}

// A deployed artifact whose credential was removed must not stop the gateway fetching or restoring the others.
func TestMissingSecretDoesNotBlockTheGatewaysOtherSecrets(t *testing.T) {
	healthy, removed := "a2a-proxies/1/upstream-auth", "a2a-proxies/2/upstream-auth"
	svc, secrets := newMultiSecretFixture(t, []string{healthy, removed}, map[string]string{healthy: "s3cret"})
	ctx := context.Background()

	listed, err := svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", true)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.NotNil(t, listed[0].Value)
	assert.Equal(t, "s3cret", *listed[0].Value)

	value, err := svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", listed[0].Handle)
	require.NoError(t, err)
	assert.Equal(t, "s3cret", value)

	_, err = svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", handleFor(t, secrets, removed))
	assert.ErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
}

// Fetching one handle reads only that secret, so an unreadable secret elsewhere does not fail it and N fetches cost
// N reads, not N².
func TestGatewaySecretValueReadsOnlyTheNamedSecret(t *testing.T) {
	refs := []string{"a2a-proxies/1/upstream-auth", "a2a-proxies/2/upstream-auth", "a2a-proxies/3/upstream-auth"}
	stored := map[string]string{refs[0]: "one", refs[1]: "two", refs[2]: "three"}
	svc, secrets := newMultiSecretFixture(t, refs, stored)
	ctx := context.Background()
	_, err := svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)
	handle := handleFor(t, secrets, refs[1])

	secrets.failing[refs[0]] = errors.New("vault unavailable")
	secrets.reads = map[string]int{}
	value, err := svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", handle)
	require.NoError(t, err)
	assert.Equal(t, "two", value)
	assert.Equal(t, map[string]int{refs[1]: 1}, secrets.reads, "the cached handle key and SQL versions need no vault read")

	// The list still fails on an error other than a missing secret: a partial list would hide an outage.
	_, err = svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", true)
	assert.ErrorContains(t, err, "vault unavailable")
}

// lateKeySecrets is a secret store in which another replica creates the handle key just after this one found none:
// the first read of the key misses although the key is stored.
type lateKeySecrets struct {
	*gwtest.Secrets
	missed bool
}

func (s *lateKeySecrets) Get(ctx context.Context, orgID, path string) (string, error) {
	if path == gatewaySecretHandleKeyPath && !s.missed {
		s.missed = true
		return "", modkit.ErrNotFound
	}
	return s.Secrets.Get(ctx, orgID, path)
}

func (s *lateKeySecrets) In(*gorm.DB) modkit.Secrets { return s }

// A replica that finds no handle key while another is creating one must use the key that was stored, not overwrite
// it: the other replica may already have sent handles under it.
func TestGatewaySecretHandleKeyCreatedConcurrentlyIsNotReplaced(t *testing.T) {
	secrets := &lateKeySecrets{Secrets: gwtest.NewSecrets()}
	ctx := context.Background()
	winner := strings.Repeat("ab", gatewaySecretHandleKeyBytes)
	require.NoError(t, secrets.Put(ctx, "ou-1", gatewaySecretHandleKeyPath, winner))
	svc := NewGatewayInternalAPIService(nil, nil, nil, nil, nil, nil, nil, secrets, gatewayKinds())

	key, err := svc.gatewaySecretHandleKey(ctx, "ou-1")
	require.NoError(t, err)
	require.True(t, secrets.missed)
	assert.Equal(t, winner, hex.EncodeToString(key))
	stored, err := secrets.Get(ctx, "ou-1", gatewaySecretHandleKeyPath)
	require.NoError(t, err)
	assert.Equal(t, winner, stored)
}

// A store that cannot create a key atomically is refused rather than risking two keys.
func TestGatewaySecretHandleKeyNeedsAtomicCreate(t *testing.T) {
	svc := NewGatewayInternalAPIService(nil, nil, nil, nil, nil, nil, nil, putOnlySecrets{gwtest.NewSecrets()}, gatewayKinds())
	_, err := svc.gatewaySecretHandleKey(context.Background(), "ou-1")
	assert.ErrorContains(t, err, "atomically")
}

// putOnlySecrets hides gwtest.Secrets' Create.
type putOnlySecrets struct{ s *gwtest.Secrets }

func (p putOnlySecrets) Prepare(ctx context.Context, o, path, v string) (context.Context, error) {
	return p.s.Prepare(ctx, o, path, v)
}

func (p putOnlySecrets) Put(ctx context.Context, o, path, v string) error {
	return p.s.Put(ctx, o, path, v)
}

func (p putOnlySecrets) Get(ctx context.Context, o, path string) (string, error) {
	return p.s.Get(ctx, o, path)
}

func (p putOnlySecrets) Delete(ctx context.Context, o, path string) error {
	return p.s.Delete(ctx, o, path)
}
func (p putOnlySecrets) In(*gorm.DB) modkit.Secrets { return p }

// keyFaultSecrets is a secret store whose handle key cannot be read, or is absent and cannot be created.
type keyFaultSecrets struct {
	*gwtest.Secrets
	getErr, createErr error
}

func (s *keyFaultSecrets) Get(ctx context.Context, orgID, path string) (string, error) {
	if path == gatewaySecretHandleKeyPath && s.getErr != nil {
		return "", s.getErr
	}
	return s.Secrets.Get(ctx, orgID, path)
}

func (s *keyFaultSecrets) Create(ctx context.Context, orgID, path, value string) (string, error) {
	if s.createErr != nil {
		return "", s.createErr
	}
	return s.Secrets.Create(ctx, orgID, path, value)
}

func (s *keyFaultSecrets) In(*gorm.DB) modkit.Secrets { return s }

// A handle key that can't be read or created fails every path that needs it, instead of sending or serving
// handles under some other key.
func TestGatewaySecretHandleKeyFailuresAreReported(t *testing.T) {
	for name, store := range map[string]*keyFaultSecrets{
		"read":   {getErr: errors.New("vault sealed")},
		"create": {getErr: modkit.ErrNotFound, createErr: errors.New("vault sealed")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
			ctx := context.Background()
			value, err := f.secrets.Get(ctx, "ou-1", f.ref)
			require.NoError(t, err)
			store.Secrets = f.secrets
			f.svc.secrets = store

			_, err = f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
			assert.ErrorContains(t, err, "vault sealed")
			_, err = f.svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", "acp-unknown")
			assert.ErrorContains(t, err, "vault sealed")
			got, err := f.svc.GetActiveAgentDeploymentByGateway(ctx, testArtifactID, "ou-1", "gw-1")
			assert.ErrorContains(t, err, "vault sealed")
			for _, yaml := range got {
				assert.NotContains(t, yaml, value)
			}
		})
	}
}

// A gateway that can't be looked up is not sent secrets in any form, and is not offered any to fetch.
func TestGatewaySecretsNeedTheGateway(t *testing.T) {
	lookupFails := errors.New("db down")
	for name, tc := range map[string]struct {
		repo *gwrepomocks.GatewayRepositoryMock
		want error
	}{
		"lookup fails": {&gwrepomocks.GatewayRepositoryMock{
			GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return nil, lookupFails },
		}, lookupFails},
		"gone": {&gwrepomocks.GatewayRepositoryMock{
			GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) {
				return nil, nil //nolint:nilnil // exercising the (nil, nil) input the service must handle
			},
		}, gwerr.ErrGatewayNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
			tc.repo.WithContextFunc = func(context.Context) gwrepo.GatewayRepository { return tc.repo }
			f.svc.gatewayRepo = tc.repo
			ctx := context.Background()

			_, err := f.svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", true)
			assert.ErrorIs(t, err, tc.want)
			_, err = f.svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", "acp-unknown")
			assert.ErrorIs(t, err, tc.want)
			_, err = f.svc.GetActiveAgentDeploymentByGateway(ctx, testArtifactID, "ou-1", "gw-1")
			assert.ErrorIs(t, err, tc.want)
		})
	}
}

// A secret that exists but can't be read fails the fetch of its handle rather than reporting it not found, so the
// gateway retries instead of dropping the credential.
func TestGatewaySecretValueReportsAnUnreadableSecret(t *testing.T) {
	ref := "a2a-proxies/1/upstream-auth"
	svc, secrets := newMultiSecretFixture(t, []string{ref}, map[string]string{ref: "s3cret"})
	ctx := context.Background()
	_, err := svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)
	handle := handleFor(t, secrets, ref)

	secrets.failing[ref] = errors.New("vault unavailable")
	_, err = svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", handle)
	assert.ErrorContains(t, err, "vault unavailable")
	assert.NotErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
}

// The secretRefs a gateway is offered come from its deployments: a failure to read them fails the request, and a
// deployment of a kind this module does not serve contributes none.
func TestGatewaySecretRefsFromDeployments(t *testing.T) {
	ctx := context.Background()
	deployed := func(kind string, content string) *gwrepomocks.DeploymentRepositoryMock {
		artifact := gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: uuid.New(), Kind: kind}
		id := uuid.New()
		return &gwrepomocks.DeploymentRepositoryMock{
			ListForGatewaySyncFunc: func(context.Context, string, string) ([]gwmodels.GatewaySyncRow, error) {
				return []gwmodels.GatewaySyncRow{
					{ArtifactRef: artifact, DeploymentID: id.String(), State: gwmodels.GatewaySyncStateDeployed},
					// A row without a valid deployment ID names no content.
					{ArtifactRef: artifact, DeploymentID: "not-a-uuid", State: gwmodels.GatewaySyncStateDeployed},
				}, nil
			},
			ListContentForGatewayFunc: func(_ context.Context, _, _ string, ids []uuid.UUID) ([]gwmodels.GatewayDeploymentContent, error) {
				assert.Equal(t, []uuid.UUID{id}, ids)
				return []gwmodels.GatewayDeploymentContent{{ArtifactRef: artifact, DeploymentID: id, Content: []byte(content)}}, nil
			},
		}
	}
	newSvc := func(repo gwrepo.DeploymentRepository) *GatewayInternalAPIService {
		return NewGatewayInternalAPIService(nil, nil, nil, repo, nil, gatewayWithDelivery(gwmodels.SecretDeliveryReference),
			nil, gwtest.NewSecrets(), gatewayKinds())
	}

	listed, err := newSvc(deployed("NotAGatewayKind", "kind: Unknown\n")).ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)
	assert.Empty(t, listed)

	_, err = newSvc(deployed(gwmodels.KindAgent, "{not yaml")).ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	assert.ErrorContains(t, err, "secret references")

	syncFails := &gwrepomocks.DeploymentRepositoryMock{
		ListForGatewaySyncFunc: func(context.Context, string, string) ([]gwmodels.GatewaySyncRow, error) {
			return nil, errors.New("db down")
		},
	}
	_, err = newSvc(syncFails).ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	assert.ErrorContains(t, err, "db down")

	contentFails := deployed(gwmodels.KindAgent, "")
	contentFails.ListContentForGatewayFunc = func(context.Context, string, string, []uuid.UUID) ([]gwmodels.GatewayDeploymentContent, error) {
		return nil, errors.New("db down")
	}
	_, err = newSvc(contentFails).GetGatewaySecretValue(ctx, "ou-1", "gw-1", "acp-unknown")
	assert.ErrorContains(t, err, "db down")
}

func TestCoreProviderReferenceLifecycle(t *testing.T) {
	ctx := context.Background()
	id, deploymentID := uuid.New(), uuid.New()
	core := &gwtest.Core{}
	setCredential := func(value string) {
		core.AddLLMProvider("ou-1", modkit.LLMProvider{ID: id.String(), Handle: "provider", Template: "openai", Main: &modkit.Upstream{URL: "https://example.com", AuthType: "api-key"}}, value)
	}
	setCredential("first-credential")
	artifact := gwmodels.ArtifactRef{ArtifactUUID: id, Kind: gwmodels.KindLLMProvider, OUID: "ou-1"}
	// The second provider was deleted after its deployment was listed.
	gone := gwmodels.ArtifactRef{ArtifactUUID: uuid.New(), Kind: gwmodels.KindLLMProvider, OUID: "ou-1"}
	goneID := uuid.New()
	repo := &gwrepomocks.DeploymentRepositoryMock{
		ListForGatewaySyncFunc: func(context.Context, string, string) ([]gwmodels.GatewaySyncRow, error) {
			return []gwmodels.GatewaySyncRow{
				{ArtifactRef: gone, DeploymentID: goneID.String(), State: gwmodels.GatewaySyncStateDeployed},
				{ArtifactRef: artifact, DeploymentID: deploymentID.String(), State: gwmodels.GatewaySyncStateDeployed},
			}, nil
		},
		ListContentForGatewayFunc: func(_ context.Context, _, _ string, ids []uuid.UUID) ([]gwmodels.GatewayDeploymentContent, error) {
			var contents []gwmodels.GatewayDeploymentContent
			for _, requested := range ids {
				ref := artifact
				if requested == goneID {
					ref = gone
				}
				contents = append(contents, gwmodels.GatewayDeploymentContent{ArtifactRef: ref, DeploymentID: requested, Content: []byte("spec: {context: /p}")})
			}
			return contents, nil
		},
	}
	svc := NewGatewayInternalAPIService(nil, nil, nil, repo, nil, gatewayWithDelivery(gwmodels.SecretDeliveryReference), core, gwtest.NewSecrets(), gatewayKinds())
	check := func(want string) string {
		list, err := svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
		require.NoError(t, err)
		require.Len(t, list, 1)
		handle := list[0].Handle
		got, err := svc.FetchDeploymentBatch(ctx, "ou-1", "gw-1", []string{deploymentID.String()})
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Contains(t, string(got[0].Content), secretPlaceholder(handle))
		assert.NotContains(t, string(got[0].Content), want)
		value, err := svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", handle)
		calls := repo.ListContentForGatewayCalls()
		require.NotEmpty(t, calls)
		assert.Equal(t, []uuid.UUID{deploymentID}, calls[len(calls)-1].DeploymentIDs)
		require.NoError(t, err)
		assert.Equal(t, want, value)
		return handle
	}
	first := check("first-credential")
	setCredential("second-credential")
	second := check("second-credential")
	assert.NotEqual(t, first, second)
	_, err := svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", first)
	assert.ErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
	setCredential("")
	_, err = svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", second)
	assert.ErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
}

func TestDeploymentSecretsExcludeInternalKeysAndForeignCredentials(t *testing.T) {
	f := newSecretFixture(t, gwmodels.SecretDeliveryReference)
	ctx := context.Background()
	_, err := f.svc.gatewaySecretHandleKey(ctx, "ou-1")
	require.NoError(t, err)
	for _, delivery := range []string{gwmodels.SecretDeliveryInline, gwmodels.SecretDeliveryReference} {
		f.svc.gatewayRepo = gatewayWithDelivery(delivery)
		replace := f.svc.secretReplacerFor(ctx, "ou-1", "gw-1")
		got, err := replace(deploymentSecret{path: gatewaySecretHandleKeyPath})
		assert.ErrorIs(t, err, modkit.ErrNotFound)
		assert.Empty(t, got)
		got, err = replace(coreSecret(modkit.CredentialRef{OrgID: "ou-2", Kind: modkit.ResourceMCPServer, ID: uuid.NewString()}))
		assert.ErrorContains(t, err, "organization mismatch")
		assert.Empty(t, got)
	}
}

// While the vault is unreachable, artifacts still render and the connection sync still lists handles: both come from
// SQL versions and the cached handle key, so the gateway keeps serving the values it holds. Only a fetch of a value
// fails, and it fails as an error the gateway retries, not as not found.
func TestRenderingAndSyncNeedNoVault(t *testing.T) {
	refs := []string{"a2a-proxies/1/upstream-auth", "a2a-proxies/2/upstream-auth"}
	svc, secrets := newMultiSecretFixture(t, refs, map[string]string{refs[0]: "one", refs[1]: "two"})
	ctx := context.Background()
	before, err := svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)
	require.Len(t, before, 2)

	down := errors.New("vault unavailable")
	for _, ref := range append(refs, gatewaySecretHandleKeyPath) {
		secrets.failing[ref] = down
	}
	secrets.reads = map[string]int{}

	after, err := svc.ListGatewaySecrets(ctx, "ou-1", "gw-1", false)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	placeholder, err := svc.secretReplacerFor(ctx, "ou-1", "gw-1")(deploymentSecret{path: refs[0]})
	require.NoError(t, err)
	assert.Equal(t, secretPlaceholder(handleFor(t, secrets, refs[0])), placeholder)
	assert.Empty(t, secrets.reads, "nothing was read from the vault")

	_, err = svc.GetGatewaySecretValue(ctx, "ou-1", "gw-1", after[0].Handle)
	assert.ErrorIs(t, err, down)
	assert.NotErrorIs(t, err, gwerr.ErrGatewaySecretNotFound)
}
