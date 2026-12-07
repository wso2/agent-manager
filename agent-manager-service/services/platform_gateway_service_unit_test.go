// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package services

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const gatewayTestOUID = "ou-acme"

func gatewayFixture(name string) *models.Gateway {
	return &models.Gateway{
		UUID:        uuid.New(),
		Name:        name,
		DisplayName: name,
		OUID:        gatewayTestOUID,
		Vhost:       name + ".example.com",
	}
}

func TestGatewayIsManaged(t *testing.T) {
	assert.True(t, (&models.Gateway{Hosting: ""}).IsManaged())
	assert.True(t, (&models.Gateway{Hosting: models.GatewayHostingManaged}).IsManaged())
	assert.False(t, (&models.Gateway{Hosting: models.GatewayHostingSelfHosted}).IsManaged())
}

func TestGetGateway_EmitsHosting(t *testing.T) {
	cases := map[string]string{
		models.GatewayHostingSelfHosted: "SELF_HOSTED",
		models.GatewayHostingManaged:    "MANAGED",
		"":                              "MANAGED",
	}
	for stored, wire := range cases {
		t.Run("stored="+stored, func(t *testing.T) {
			gateway := gatewayFixture("edge")
			gateway.Hosting = stored
			repo := &repomocks.GatewayRepositoryMock{
				GetByUUIDFunc: func(string) (*models.Gateway, error) { return gateway, nil },
			}
			svc := NewPlatformGatewayService(repo, nil)

			resp, err := svc.GetGateway(gateway.UUID.String(), gatewayTestOUID)

			require.NoError(t, err)
			assert.Equal(t, wire, resp.Hosting)
		})
	}
}

// The spec advertises the path param as "Gateway UUID or name", and a name used to
// be rejected with a bare error that matched no case in handleGatewayErrors and
// surfaced as HTTP 500.
func TestGetGateway_ResolvesByName(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &repomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*models.Gateway, error) {
			assert.Equal(t, "edge", name)
			assert.Equal(t, gatewayTestOUID, ouID)
			return gateway, nil
		},
		// GetByUUIDFunc nil: a name must not be looked up as a UUID.
	}
	svc := NewPlatformGatewayService(repo, nil)

	resp, err := svc.GetGateway("edge", gatewayTestOUID)

	require.NoError(t, err)
	assert.Equal(t, gateway.UUID.String(), resp.ID)
	assert.Equal(t, "edge", resp.Name)
}

func TestGetGateway_ResolvesByUUID(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &repomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(gatewayID string) (*models.Gateway, error) {
			assert.Equal(t, gateway.UUID.String(), gatewayID)
			return gateway, nil
		},
		// GetByNameAndOrgIDFunc nil: a UUID must not fall through to a name lookup.
	}
	svc := NewPlatformGatewayService(repo, nil)

	resp, err := svc.GetGateway(gateway.UUID.String(), gatewayTestOUID)

	require.NoError(t, err)
	assert.Equal(t, gateway.UUID.String(), resp.ID)
}

func TestGetGateway_UnknownNameIsNotFound(t *testing.T) {
	repo := &repomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(_, _ string) (*models.Gateway, error) {
			return nil, utils.ErrGatewayNotFound
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	_, err := svc.GetGateway("ghost", gatewayTestOUID)

	assert.ErrorIs(t, err, utils.ErrGatewayNotFound)
}

func TestGetGateway_UnknownUUIDIsNotFound(t *testing.T) {
	repo := &repomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(_ string) (*models.Gateway, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	_, err := svc.GetGateway(uuid.New().String(), gatewayTestOUID)

	assert.ErrorIs(t, err, utils.ErrGatewayNotFound)
}

// The name branch used to return the repository error verbatim, so a bare failure
// matched no case in handleGatewayErrors and surfaced as a 500 instead of a 404.
func TestGetGateway_UnknownNameFromGormIsNotFound(t *testing.T) {
	repo := &repomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(_, _ string) (*models.Gateway, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	_, err := svc.GetGateway("ghost", gatewayTestOUID)

	assert.ErrorIs(t, err, utils.ErrGatewayNotFound)
}

// A nil gateway with no error reached GetGateway's OUID check and panicked.
func TestGetGateway_NilGatewayWithoutErrorIsNotFound(t *testing.T) {
	repo := &repomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(_, _ string) (*models.Gateway, error) {
			return nil, nil //nolint:nilnil // the shape under test
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	_, err := svc.GetGateway("ghost", gatewayTestOUID)

	assert.ErrorIs(t, err, utils.ErrGatewayNotFound)
}

// A real repository failure must not be flattened into not-found.
func TestGetGateway_RepositoryErrorIsNotMaskedAsNotFound(t *testing.T) {
	boom := errors.New("connection refused")
	repo := &repomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(_ string) (*models.Gateway, error) {
			return nil, boom
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	_, err := svc.GetGateway(uuid.New().String(), gatewayTestOUID)

	assert.ErrorIs(t, err, boom)
	assert.NotErrorIs(t, err, utils.ErrGatewayNotFound)
}

// Org isolation: a gateway UUID from another org reads as absent, not forbidden.
func TestGetGateway_OtherOrgGatewayIsNotFound(t *testing.T) {
	gateway := gatewayFixture("edge")
	gateway.OUID = "ou-other"
	repo := &repomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(_ string) (*models.Gateway, error) {
			return gateway, nil
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	_, err := svc.GetGateway(gateway.UUID.String(), gatewayTestOUID)

	assert.ErrorIs(t, err, utils.ErrGatewayNotFound)
}

// fakeButValidShapedToken builds a token string that passes VerifyToken's
// format/UUID checks (36-byte UUID + "-" + random suffix) but was never
// issued — the exact shape an anonymous DoS attempt would submit.
func fakeButValidShapedToken() string {
	return uuid.New().String() + "-kQpL8vK9zXwR3tYbN7cF2mJ5hD1sA6e"
}

// Before the fix, GetActiveTokenByPrefix ran once per call with no negative
// caching: an anonymous caller submitting the same fake-but-valid-shaped key
// repeatedly triggered one real DB query every single time. This guards that
// a confirmed miss is remembered so a second lookup for the identical prefix
// is served from memory instead of hitting the repository again.
func TestVerifyToken_RepeatedFakeKey_DoesNotHitDBTwice(t *testing.T) {
	fakeToken := fakeButValidShapedToken()
	dbCalls := 0
	repo := &repomocks.GatewayRepositoryMock{
		GetActiveTokenByPrefixFunc: func(_ context.Context, _ string) (*models.GatewayToken, error) {
			dbCalls++
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	_, err1 := svc.VerifyToken(context.Background(), fakeToken)
	_, err2 := svc.VerifyToken(context.Background(), fakeToken)

	assert.Error(t, err1)
	assert.Error(t, err2)
	assert.Equal(t, 1, dbCalls, "a repeated lookup for the same confirmed-absent prefix must be served from the negative cache, not the DB")
}

// Concurrent requests for the same missing prefix must be coalesced into a
// single repository call via singleflight, not one call per goroutine — the
// negative cache alone only protects *sequential* repeats, since concurrent
// callers can all observe IsKnownMiss==false before any of them has recorded
// the miss.
func TestVerifyToken_ConcurrentRequestsForSameMissingPrefix_SingleDBCall(t *testing.T) {
	fakeToken := fakeButValidShapedToken()
	var dbCalls atomic.Int32
	release := make(chan struct{})
	repo := &repomocks.GatewayRepositoryMock{
		GetActiveTokenByPrefixFunc: func(_ context.Context, _ string) (*models.GatewayToken, error) {
			dbCalls.Add(1)
			<-release // hold every call open until all goroutines have started
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	const concurrency = 20
	var wg sync.WaitGroup
	wg.Add(concurrency)
	for i := 0; i < concurrency; i++ {
		go func() {
			defer wg.Done()
			_, err := svc.VerifyToken(context.Background(), fakeToken)
			assert.Error(t, err)
		}()
	}

	// Give every goroutine a chance to reach the singleflight-coalesced call
	// before releasing it, so a naive (non-serialized) implementation would
	// have already dispatched its own separate DB calls by now.
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	assert.Equal(t, int32(1), dbCalls.Load(), "concurrent requests for one missing prefix must produce only one repository call")
}

func TestVerifyToken_PropagatesContextToRepository(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeToken := fakeButValidShapedToken()
		var receivedCtx context.Context
		release := make(chan struct{})
		defer close(release)
		repo := &repomocks.GatewayRepositoryMock{
			GetActiveTokenByPrefixFunc: func(ctx context.Context, _ string) (*models.GatewayToken, error) {
				receivedCtx = ctx
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-release:
					return nil, gorm.ErrRecordNotFound
				}
			},
		}
		svc := NewPlatformGatewayService(repo, nil)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := svc.VerifyToken(ctx, fakeToken)
			done <- err
		}()
		synctest.Wait()
		require.Equal(t, ctx, receivedCtx)

		cancel()
		synctest.Wait()
		require.Len(t, done, 1)
		assert.ErrorIs(t, <-done, context.Canceled)
	})
}

func TestLookupTokenForVerification_WaiterCanCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ownerCtx, cancelOwner := context.WithCancel(t.Context())
		defer cancelOwner()
		waiterCtx, cancelWaiter := context.WithCancel(t.Context())
		defer cancelWaiter()
		repo := &repomocks.GatewayRepositoryMock{
			GetActiveTokenByPrefixFunc: func(ctx context.Context, _ string) (*models.GatewayToken, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}
		svc := NewPlatformGatewayService(repo, nil)
		prefix := uuid.NewString()
		go func() {
			_, _ = svc.lookupTokenForVerification(ownerCtx, prefix)
		}()
		synctest.Wait()

		done := make(chan error, 1)
		go func() {
			_, err := svc.lookupTokenForVerification(waiterCtx, prefix)
			done <- err
		}()
		synctest.Wait()
		require.Len(t, repo.GetActiveTokenByPrefixCalls(), 1)

		cancelWaiter()
		synctest.Wait()
		require.Len(t, done, 1, "waiter returns while the first lookup is still running")
		assert.ErrorIs(t, <-done, context.Canceled)
		assert.NoError(t, ownerCtx.Err())
	})
}

func TestLookupTokenForVerification_WaiterRetriesAfterOwnerCancels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ownerCtx, cancelOwner := context.WithCancel(t.Context())
		defer cancelOwner()
		active := &models.GatewayToken{UUID: uuid.New()}
		repo := &repomocks.GatewayRepositoryMock{
			GetActiveTokenByPrefixFunc: func(ctx context.Context, _ string) (*models.GatewayToken, error) {
				if ctx == ownerCtx {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return active, nil
			},
		}
		svc := NewPlatformGatewayService(repo, nil)
		prefix := uuid.NewString()
		go func() {
			_, _ = svc.lookupTokenForVerification(ownerCtx, prefix)
		}()
		synctest.Wait()

		type result struct {
			token *models.GatewayToken
			err   error
		}
		done := make(chan result, 1)
		go func() {
			token, err := svc.lookupTokenForVerification(t.Context(), prefix)
			done <- result{token: token, err: err}
		}()
		synctest.Wait()
		require.Len(t, repo.GetActiveTokenByPrefixCalls(), 1)

		cancelOwner()
		synctest.Wait()
		require.Len(t, done, 1)
		got := <-done
		require.NoError(t, got.err)
		assert.Same(t, active, got.token)
		calls := repo.GetActiveTokenByPrefixCalls()
		require.Len(t, calls, 2)
		assert.Equal(t, t.Context(), calls[1].Ctx)
	})
}

func TestVerifyToken_RejectsRevokedTokenAcrossServiceInstances(t *testing.T) {
	ctx := context.Background()
	gateway := gatewayFixture("edge")
	plainToken, prefix, err := generateToken()
	require.NoError(t, err)
	salt, err := generateSalt()
	require.NoError(t, err)
	token := &models.GatewayToken{
		UUID:        uuid.New(),
		GatewayUUID: gateway.UUID,
		TokenPrefix: prefix,
		TokenHash:   hashToken(plainToken, salt),
		Salt:        hex.EncodeToString(salt),
	}

	revoked := false
	repo := &repomocks.GatewayRepositoryMock{
		GetActiveTokenByPrefixFunc: func(_ context.Context, tokenPrefix string) (*models.GatewayToken, error) {
			assert.Equal(t, prefix, tokenPrefix)
			if revoked {
				return nil, gorm.ErrRecordNotFound
			}
			return token, nil
		},
		GetByUUIDFunc: func(id string) (*models.Gateway, error) {
			require.Equal(t, gateway.UUID.String(), id)
			return gateway, nil
		},
		GetTokenByUUIDFunc: func(id string) (*models.GatewayToken, error) {
			require.Equal(t, token.UUID.String(), id)
			return token, nil
		},
		RevokeTokenFunc: func(id string) error {
			require.Equal(t, token.UUID.String(), id)
			revoked = true
			return nil
		},
	}
	first := NewPlatformGatewayService(repo, nil)
	second := NewPlatformGatewayService(repo, nil)

	for _, service := range []*PlatformGatewayService{first, second, second} {
		verified, tokenID, verifyErr := service.VerifyTokenWithID(ctx, plainToken)
		require.NoError(t, verifyErr)
		require.Same(t, gateway, verified)
		require.Equal(t, token.UUID, tokenID)
	}
	require.Len(t, repo.GetByUUIDCalls(), 2, "each service caches the gateway metadata")
	require.Len(t, repo.GetActiveTokenByPrefixCalls(), 3, "a cached gateway still needs a fresh token lookup")

	require.NoError(t, first.RevokeTokenByID(token.UUID.String(), gateway.UUID.String(), gateway.OUID))

	for _, service := range []*PlatformGatewayService{first, second} {
		verified, verifyErr := service.VerifyToken(ctx, plainToken)
		require.Error(t, verifyErr)
		require.Nil(t, verified)
	}
	require.Len(t, repo.GetActiveTokenByPrefixCalls(), 4, "the second service reads the revocation from the database")
}

func TestRotateToken_ThirdTokenIsLimitError(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &repomocks.GatewayRepositoryMock{
		GetByUUIDFunc:              func(string) (*models.Gateway, error) { return gateway, nil },
		CreateTokenWithinLimitFunc: func(*models.GatewayToken, int) error { return utils.ErrGatewayTokenLimitReached },
	}
	svc := NewPlatformGatewayService(repo, nil)

	_, err := svc.RotateToken(gateway.UUID.String(), gatewayTestOUID)

	assert.ErrorIs(t, err, utils.ErrGatewayTokenLimitReached)
}

// The limit is enforced by the repository under its per-gateway lock; the service asks for
// two active tokens and returns the new token's value once.
func TestRotateToken_CreatesTokenWithinTheTwoTokenLimit(t *testing.T) {
	gateway := gatewayFixture("edge")
	var stored *models.GatewayToken
	repo := &repomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*models.Gateway, error) { return gateway, nil },
		CreateTokenWithinLimitFunc: func(token *models.GatewayToken, _ int) error {
			stored = token
			return nil
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	resp, err := svc.RotateToken(gateway.UUID.String(), gatewayTestOUID)

	require.NoError(t, err)
	require.Len(t, repo.CreateTokenWithinLimitCalls(), 1)
	assert.Equal(t, 2, repo.CreateTokenWithinLimitCalls()[0].MaxActive)
	assert.Equal(t, gateway.UUID, stored.GatewayUUID)
	assert.Equal(t, "active", stored.Status)
	assert.Equal(t, stored.UUID.String(), resp.ID)
	assert.NotEmpty(t, resp.Token)
	assert.NotContains(t, stored.TokenHash, resp.Token, "only the hash may be stored")
}

func TestRevokeToken_UnknownIsNotFound(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &repomocks.GatewayRepositoryMock{
		GetByUUIDFunc:      func(string) (*models.Gateway, error) { return gateway, nil },
		GetTokenByUUIDFunc: func(string) (*models.GatewayToken, error) { return nil, gorm.ErrRecordNotFound },
	}
	svc := NewPlatformGatewayService(repo, nil)

	err := svc.RevokeTokenByID(uuid.New().String(), gateway.UUID.String(), gatewayTestOUID)

	assert.ErrorIs(t, err, utils.ErrGatewayTokenNotFound)
}

func TestRevokeToken_OtherGatewaysTokenIsNotFound(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &repomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*models.Gateway, error) { return gateway, nil },
		GetTokenByUUIDFunc: func(string) (*models.GatewayToken, error) {
			return &models.GatewayToken{UUID: uuid.New(), GatewayUUID: uuid.New()}, nil
		},
	}
	svc := NewPlatformGatewayService(repo, nil)

	err := svc.RevokeTokenByID(uuid.New().String(), gateway.UUID.String(), gatewayTestOUID)

	assert.ErrorIs(t, err, utils.ErrGatewayTokenNotFound)
}

func TestValidateGatewayInput_IsInvalidInput(t *testing.T) {
	svc := NewPlatformGatewayService(&repomocks.GatewayRepositoryMock{}, nil)

	err := svc.validateGatewayInput(gatewayTestOUID, strings.Repeat("a", 65), "Edge", "edge.example.com")

	require.ErrorIs(t, err, utils.ErrInvalidInput)
	ve := utils.IsValidationError(err)
	require.NotNil(t, ve)
	assert.Equal(t, "Gateway name must be 3 to 64 characters", ve.Message)
}

func updateRepo(gw *models.Gateway) *repomocks.GatewayRepositoryMock {
	return &repomocks.GatewayRepositoryMock{
		GetByUUIDFunc:     func(string) (*models.Gateway, error) { return gw, nil },
		UpdateGatewayFunc: func(*models.Gateway) error { return nil },
	}
}

func TestUpdateGateway_RejectsRuntimeURLOnSelfHostedGateway(t *testing.T) {
	gw := gatewayFixture("dev-edge")
	gw.Hosting = models.GatewayHostingSelfHosted
	repo := updateRepo(gw)
	svc := NewPlatformGatewayService(repo, nil)
	runtimeURL := "http://gw.ns.svc:8080"

	_, err := svc.UpdateGateway(gw.UUID.String(), gatewayTestOUID, nil, nil, nil, nil, &runtimeURL)

	require.ErrorIs(t, err, utils.ErrInvalidInput)
	assert.Empty(t, repo.UpdateGatewayCalls())
}

func TestUpdateGateway_RejectsInvalidDisplayName(t *testing.T) {
	for _, displayName := range []string{"", "   ", strings.Repeat("a", 129)} {
		gw := gatewayFixture("dev-edge")
		repo := updateRepo(gw)
		svc := NewPlatformGatewayService(repo, nil)

		_, err := svc.UpdateGateway(gw.UUID.String(), gatewayTestOUID, nil, &displayName, nil, nil, nil)

		require.ErrorIs(t, err, utils.ErrInvalidInput, "displayName %q", displayName)
		assert.Empty(t, repo.UpdateGatewayCalls())
	}
}

func TestUpdateGateway_AllowsEmptyRuntimeURLOnSelfHostedGateway(t *testing.T) {
	gw := gatewayFixture("dev-edge")
	gw.Hosting = models.GatewayHostingSelfHosted
	repo := updateRepo(gw)
	svc := NewPlatformGatewayService(repo, nil)
	runtimeURL := ""

	_, err := svc.UpdateGateway(gw.UUID.String(), gatewayTestOUID, nil, nil, nil, nil, &runtimeURL)

	require.NoError(t, err)
	require.Len(t, repo.UpdateGatewayCalls(), 1)
	assert.Empty(t, repo.UpdateGatewayCalls()[0].Gateway.RuntimeURL)
}

func TestUpdateGateway_ManagedRuntimeURLUnchanged(t *testing.T) {
	gw := gatewayFixture("dev-managed")
	gw.Hosting = models.GatewayHostingManaged
	repo := updateRepo(gw)
	svc := NewPlatformGatewayService(repo, nil)
	runtimeURL := " http://gw.ns.svc:8080 "

	_, err := svc.UpdateGateway(gw.UUID.String(), gatewayTestOUID, nil, nil, nil, nil, &runtimeURL)

	require.NoError(t, err)
	require.Len(t, repo.UpdateGatewayCalls(), 1)
	assert.Equal(t, "http://gw.ns.svc:8080", repo.UpdateGatewayCalls()[0].Gateway.RuntimeURL)
}

func TestAssignGatewayToEnvironment_RefusesSelfHostedToAnotherEnvironment(t *testing.T) {
	gw := gatewayFixture("dev-edge")
	gw.Hosting = models.GatewayHostingSelfHosted
	repo := mappingRepo(gw, 0)
	svc := NewPlatformGatewayService(repo, nil)

	err := svc.AssignGatewayToEnvironment(gw.UUID.String(), uuid.NewString())

	require.ErrorIs(t, err, utils.ErrGatewayEnvironmentFixed)
	assert.Empty(t, repo.CreateEnvironmentMappingTxCalls())
}

func TestAssignGatewayToEnvironment_SelfHostedSameEnvironmentIsNoop(t *testing.T) {
	gw := gatewayFixture("dev-edge")
	gw.Hosting = models.GatewayHostingSelfHosted
	env := uuid.New()
	repo := mappingRepo(gw, 0)
	repo.EnvironmentMappingExistsFunc = func(_, envID string) (bool, error) { return envID == env.String(), nil }
	repo.GetEnvironmentMappingsByGatewayIDFunc = func(string) ([]models.GatewayEnvironmentMapping, error) {
		return []models.GatewayEnvironmentMapping{{GatewayUUID: gw.UUID, EnvironmentUUID: env}}, nil
	}
	svc := NewPlatformGatewayService(repo, nil)

	require.NoError(t, svc.AssignGatewayToEnvironment(gw.UUID.String(), env.String()))
	assert.Empty(t, repo.CreateEnvironmentMappingTxCalls())
}
