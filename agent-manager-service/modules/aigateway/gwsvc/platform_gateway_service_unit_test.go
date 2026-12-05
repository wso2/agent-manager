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
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const gatewayTestOUID = "ou-acme"

func gatewayFixture(name string) *gwmodels.Gateway {
	return &gwmodels.Gateway{
		UUID:        uuid.New(),
		Name:        name,
		DisplayName: name,
		OUID:        gatewayTestOUID,
		Vhost:       name + ".example.com",
	}
}

func TestGatewayIsManaged(t *testing.T) {
	assert.True(t, (&gwmodels.Gateway{Hosting: ""}).IsManaged())
	assert.True(t, (&gwmodels.Gateway{Hosting: gwmodels.GatewayHostingManaged}).IsManaged())
	assert.False(t, (&gwmodels.Gateway{Hosting: gwmodels.GatewayHostingSelfHosted}).IsManaged())
}

func TestGetGateway_EmitsHosting(t *testing.T) {
	cases := map[string]string{
		gwmodels.GatewayHostingSelfHosted: "SELF_HOSTED",
		gwmodels.GatewayHostingManaged:    "MANAGED",
		"":                                "MANAGED",
	}
	for stored, wire := range cases {
		t.Run("stored="+stored, func(t *testing.T) {
			gateway := gatewayFixture("edge")
			gateway.Hosting = stored
			repo := &gwrepomocks.GatewayRepositoryMock{
				GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return gateway, nil },
			}
			svc := NewPlatformGatewayService(repo)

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
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) {
			assert.Equal(t, "edge", name)
			assert.Equal(t, gatewayTestOUID, ouID)
			return gateway, nil
		},
		// GetByUUIDFunc nil: a name must not be looked up as a UUID.
	}
	svc := NewPlatformGatewayService(repo)

	resp, err := svc.GetGateway("edge", gatewayTestOUID)

	require.NoError(t, err)
	assert.Equal(t, gateway.UUID.String(), resp.ID)
	assert.Equal(t, "edge", resp.Name)
}

func TestGetGateway_ResolvesByUUID(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(gatewayID string) (*gwmodels.Gateway, error) {
			assert.Equal(t, gateway.UUID.String(), gatewayID)
			return gateway, nil
		},
		// GetByNameAndOrgIDFunc nil: a UUID must not fall through to a name lookup.
	}
	svc := NewPlatformGatewayService(repo)

	resp, err := svc.GetGateway(gateway.UUID.String(), gatewayTestOUID)

	require.NoError(t, err)
	assert.Equal(t, gateway.UUID.String(), resp.ID)
}

func TestGetGateway_UnknownNameIsNotFound(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(_, _ string) (*gwmodels.Gateway, error) {
			return nil, gwerr.ErrGatewayNotFound
		},
	}
	svc := NewPlatformGatewayService(repo)

	_, err := svc.GetGateway("ghost", gatewayTestOUID)

	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

func TestGetGateway_UnknownUUIDIsNotFound(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(_ string) (*gwmodels.Gateway, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := NewPlatformGatewayService(repo)

	_, err := svc.GetGateway(uuid.New().String(), gatewayTestOUID)

	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

// The name branch used to return the repository error verbatim, so a bare failure
// matched no case in handleGatewayErrors and surfaced as a 500 instead of a 404.
func TestGetGateway_UnknownNameFromGormIsNotFound(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(_, _ string) (*gwmodels.Gateway, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := NewPlatformGatewayService(repo)

	_, err := svc.GetGateway("ghost", gatewayTestOUID)

	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

// A nil gateway with no error reached GetGateway's OUID check and panicked.
func TestGetGateway_NilGatewayWithoutErrorIsNotFound(t *testing.T) {
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(_, _ string) (*gwmodels.Gateway, error) {
			return nil, nil //nolint:nilnil // the shape under test
		},
	}
	svc := NewPlatformGatewayService(repo)

	_, err := svc.GetGateway("ghost", gatewayTestOUID)

	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

// A real repository failure must not be flattened into not-found.
func TestGetGateway_RepositoryErrorIsNotMaskedAsNotFound(t *testing.T) {
	boom := errors.New("connection refused")
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(_ string) (*gwmodels.Gateway, error) {
			return nil, boom
		},
	}
	svc := NewPlatformGatewayService(repo)

	_, err := svc.GetGateway(uuid.New().String(), gatewayTestOUID)

	assert.ErrorIs(t, err, boom)
	assert.NotErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

// Org isolation: a gateway UUID from another org reads as absent, not forbidden.
func TestGetGateway_OtherOrgGatewayIsNotFound(t *testing.T) {
	gateway := gatewayFixture("edge")
	gateway.OUID = "ou-other"
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(_ string) (*gwmodels.Gateway, error) {
			return gateway, nil
		},
	}
	svc := NewPlatformGatewayService(repo)

	_, err := svc.GetGateway(gateway.UUID.String(), gatewayTestOUID)

	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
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
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetActiveTokenByPrefixFunc: func(_ context.Context, _ string) (*gwmodels.GatewayToken, error) {
			dbCalls++
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := NewPlatformGatewayService(repo)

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
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetActiveTokenByPrefixFunc: func(_ context.Context, _ string) (*gwmodels.GatewayToken, error) {
			dbCalls.Add(1)
			<-release // hold every call open until all goroutines have started
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := NewPlatformGatewayService(repo)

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

// A cancelled context must reach the repository call so an in-flight DB
// lookup can actually be aborted — the fix threads ctx through VerifyToken
// instead of the DB call running to completion regardless of the caller
// having already given up.
func TestVerifyToken_PropagatesContextToRepository(t *testing.T) {
	fakeToken := fakeButValidShapedToken()
	var receivedCtx context.Context
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetActiveTokenByPrefixFunc: func(ctx context.Context, _ string) (*gwmodels.GatewayToken, error) {
			receivedCtx = ctx
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := NewPlatformGatewayService(repo)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := svc.VerifyToken(ctx, fakeToken)

	require.Error(t, err)
	require.NotNil(t, receivedCtx, "GetActiveTokenByPrefix must be reached with the caller's context, not a detached one")
	assert.ErrorIs(t, receivedCtx.Err(), context.Canceled, "the repository must receive the caller's (cancelled) context, not context.Background()")
}

func TestRotateToken_ThirdTokenIsLimitError(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc:         func(string) (*gwmodels.Gateway, error) { return gateway, nil },
		CountActiveTokensFunc: func(string) (int, error) { return 2, nil },
	}
	svc := NewPlatformGatewayService(repo)

	_, err := svc.RotateToken(context.Background(), gateway.UUID.String(), gatewayTestOUID)

	assert.ErrorIs(t, err, gwerr.ErrGatewayTokenLimitReached)
}

func TestRevokeToken_UnknownIsNotFound(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc:      func(string) (*gwmodels.Gateway, error) { return gateway, nil },
		GetTokenByUUIDFunc: func(string) (*gwmodels.GatewayToken, error) { return nil, gorm.ErrRecordNotFound },
	}
	svc := NewPlatformGatewayService(repo)

	err := svc.RevokeTokenByID(context.Background(), uuid.New().String(), gateway.UUID.String(), gatewayTestOUID)

	assert.ErrorIs(t, err, gwerr.ErrGatewayTokenNotFound)
}

func TestRevokeToken_OtherGatewaysTokenIsNotFound(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return gateway, nil },
		GetTokenByUUIDFunc: func(string) (*gwmodels.GatewayToken, error) {
			return &gwmodels.GatewayToken{UUID: uuid.New(), GatewayUUID: uuid.New()}, nil
		},
	}
	svc := NewPlatformGatewayService(repo)

	err := svc.RevokeTokenByID(context.Background(), uuid.New().String(), gateway.UUID.String(), gatewayTestOUID)

	assert.ErrorIs(t, err, gwerr.ErrGatewayTokenNotFound)
}

// Token routes take a gateway's name as well as its UUID, and act on its UUID.
func TestTokens_ResolveGatewayByName(t *testing.T) {
	gateway := gatewayFixture("edge")
	var counted, listed string
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) {
			if name == "edge" && ouID == gatewayTestOUID {
				return gateway, nil
			}
			return nil, gwerr.ErrGatewayNotFound
		},
		CountActiveTokensFunc: func(id string) (int, error) { counted = id; return 0, nil },
		CreateTokenFunc:       func(*gwmodels.GatewayToken) error { return nil },
		GetActiveTokensByGatewayUUIDFunc: func(id string) ([]*gwmodels.GatewayToken, error) {
			listed = id
			return nil, nil
		},
	}
	svc := NewPlatformGatewayService(repo)

	rotated, err := svc.RotateToken(context.Background(), "edge", gatewayTestOUID)
	require.NoError(t, err)
	assert.Equal(t, gateway.UUID.String(), rotated.GatewayID)
	assert.Equal(t, gateway.UUID.String(), counted)

	_, err = svc.ListTokens("edge", gatewayTestOUID)
	require.NoError(t, err)
	assert.Equal(t, gateway.UUID.String(), listed)

	_, err = svc.RotateToken(context.Background(), "edge", "another-org")
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

func TestRevokeToken_ByGatewayName(t *testing.T) {
	gateway := gatewayFixture("edge")
	token := &gwmodels.GatewayToken{UUID: uuid.New(), GatewayUUID: gateway.UUID, TokenPrefix: "p"}
	var revoked string
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(string, string) (*gwmodels.Gateway, error) { return gateway, nil },
		GetTokenByUUIDFunc:    func(string) (*gwmodels.GatewayToken, error) { return token, nil },
		RevokeTokenFunc:       func(id string) error { revoked = id; return nil },
	}
	svc := NewPlatformGatewayService(repo)

	require.NoError(t, svc.RevokeTokenByID(context.Background(), token.UUID.String(), "edge", gatewayTestOUID))
	assert.Equal(t, token.UUID.String(), revoked)
}

func TestValidateGatewayInput_IsInvalidInput(t *testing.T) {
	svc := NewPlatformGatewayService(&gwrepomocks.GatewayRepositoryMock{})

	err := svc.validateGatewayInput(gatewayTestOUID, strings.Repeat("a", 65), "Edge", "edge.example.com")

	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	ve := httpx.IsValidationError(err)
	require.NotNil(t, ve)
	assert.Equal(t, "Gateway name must be 3 to 64 characters", ve.Message)
}

// A UUID-shaped name would be read as a UUID by every route, so it would name two gateways.
func TestValidateGatewayInput_RefusesUUIDShapedName(t *testing.T) {
	svc := NewPlatformGatewayService(&gwrepomocks.GatewayRepositoryMock{})

	err := svc.validateGatewayInput(gatewayTestOUID, "11111111-1111-4111-8111-111111111111", "Edge", "edge.example.com")

	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Equal(t, "Gateway name cannot be a UUID", httpx.IsValidationError(err).Message)
	require.NoError(t, svc.validateGatewayInput(gatewayTestOUID, "edge-1111", "Edge", "edge.example.com"))
}

func updateRepo(gw *gwmodels.Gateway) *gwrepomocks.GatewayRepositoryMock {
	return &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc:     func(string) (*gwmodels.Gateway, error) { return gw, nil },
		UpdateGatewayFunc: func(*gwmodels.Gateway) error { return nil },
	}
}

func TestUpdateGateway_RejectsRuntimeURLOnSelfHostedGateway(t *testing.T) {
	gw := gatewayFixture("dev-edge")
	gw.Hosting = gwmodels.GatewayHostingSelfHosted
	repo := updateRepo(gw)
	svc := NewPlatformGatewayService(repo)
	runtimeURL := "http://gw.ns.svc:8080"

	_, err := svc.UpdateGateway(gw.UUID.String(), gatewayTestOUID, nil, nil, nil, nil, &runtimeURL)

	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Empty(t, repo.UpdateGatewayCalls())
}

func TestUpdateGateway_RejectsInvalidDisplayName(t *testing.T) {
	for _, displayName := range []string{"", "   ", strings.Repeat("a", 129)} {
		gw := gatewayFixture("dev-edge")
		repo := updateRepo(gw)
		svc := NewPlatformGatewayService(repo)

		_, err := svc.UpdateGateway(gw.UUID.String(), gatewayTestOUID, nil, &displayName, nil, nil, nil)

		require.ErrorIs(t, err, httpx.ErrInvalidInput, "displayName %q", displayName)
		assert.Empty(t, repo.UpdateGatewayCalls())
	}
}

func TestUpdateGateway_AllowsEmptyRuntimeURLOnSelfHostedGateway(t *testing.T) {
	gw := gatewayFixture("dev-edge")
	gw.Hosting = gwmodels.GatewayHostingSelfHosted
	repo := updateRepo(gw)
	svc := NewPlatformGatewayService(repo)
	runtimeURL := ""

	_, err := svc.UpdateGateway(gw.UUID.String(), gatewayTestOUID, nil, nil, nil, nil, &runtimeURL)

	require.NoError(t, err)
	require.Len(t, repo.UpdateGatewayCalls(), 1)
	assert.Empty(t, repo.UpdateGatewayCalls()[0].Gateway.RuntimeURL)
}

func TestUpdateGateway_ManagedRuntimeURLUnchanged(t *testing.T) {
	gw := gatewayFixture("dev-managed")
	gw.Hosting = gwmodels.GatewayHostingManaged
	repo := updateRepo(gw)
	svc := NewPlatformGatewayService(repo)
	runtimeURL := " http://gw.ns.svc:8080 "

	_, err := svc.UpdateGateway(gw.UUID.String(), gatewayTestOUID, nil, nil, nil, nil, &runtimeURL)

	require.NoError(t, err)
	require.Len(t, repo.UpdateGatewayCalls(), 1)
	assert.Equal(t, "http://gw.ns.svc:8080", repo.UpdateGatewayCalls()[0].Gateway.RuntimeURL)
}

func TestAssignGatewayToEnvironment_RefusesSelfHostedToAnotherEnvironment(t *testing.T) {
	gw := gatewayFixture("dev-edge")
	gw.Hosting = gwmodels.GatewayHostingSelfHosted
	repo := mappingRepo(gw, 0)
	svc := NewPlatformGatewayService(repo)

	err := svc.AssignGatewayToEnvironment(gw.UUID.String(), uuid.NewString())

	require.ErrorIs(t, err, gwerr.ErrGatewayEnvironmentFixed)
	assert.Empty(t, repo.CreateEnvironmentMappingTxCalls())
}

func TestAssignGatewayToEnvironment_SelfHostedSameEnvironmentIsNoop(t *testing.T) {
	gw := gatewayFixture("dev-edge")
	gw.Hosting = gwmodels.GatewayHostingSelfHosted
	env := uuid.New()
	repo := mappingRepo(gw, 0)
	repo.EnvironmentMappingExistsFunc = func(_, envID string) (bool, error) { return envID == env.String(), nil }
	repo.GetEnvironmentMappingsByGatewayIDFunc = func(string) ([]gwmodels.GatewayEnvironmentMapping, error) {
		return []gwmodels.GatewayEnvironmentMapping{{GatewayUUID: gw.UUID, EnvironmentUUID: env}}, nil
	}
	svc := NewPlatformGatewayService(repo)

	require.NoError(t, svc.AssignGatewayToEnvironment(gw.UUID.String(), env.String()))
	assert.Empty(t, repo.CreateEnvironmentMappingTxCalls())
}

// Each token comes with a gateway-controller workload credential, issued for the token's gateway.
func TestRotateToken_IssuesAWorkloadCredential(t *testing.T) {
	gateway := gatewayFixture("edge")
	var created *gwmodels.GatewayToken
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc:         func(string) (*gwmodels.Gateway, error) { return gateway, nil },
		CountActiveTokensFunc: func(string) (int, error) { return 0, nil },
		CreateTokenFunc:       func(tok *gwmodels.GatewayToken) error { created = tok; return nil },
	}
	creds := &GatewayCredentialsMock{
		IssueFunc: func(_ context.Context, gw *gwmodels.Gateway, tokenID uuid.UUID) (string, error) {
			assert.Equal(t, gateway.UUID, gw.UUID)
			assert.Equal(t, created.UUID, tokenID)
			return "cred-id.secret", nil
		},
	}
	svc := NewPlatformGatewayService(repo).WithCredentials(creds)

	resp, err := svc.RotateToken(context.Background(), gateway.UUID.String(), gatewayTestOUID)

	require.NoError(t, err)
	assert.Equal(t, "cred-id.secret", resp.WorkloadCredential)
	assert.Len(t, creds.IssueCalls(), 1)
}

// A token whose credential could not be issued is revoked again and never handed out.
func TestRotateToken_CredentialFailureRevokesTheToken(t *testing.T) {
	gateway := gatewayFixture("edge")
	var created *gwmodels.GatewayToken
	var revoked string
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc:         func(string) (*gwmodels.Gateway, error) { return gateway, nil },
		CountActiveTokensFunc: func(string) (int, error) { return 0, nil },
		CreateTokenFunc:       func(tok *gwmodels.GatewayToken) error { created = tok; return nil },
		RevokeTokenFunc:       func(id string) error { revoked = id; return nil },
	}
	issueErr := errors.New("audit unavailable")
	creds := &GatewayCredentialsMock{
		IssueFunc: func(context.Context, *gwmodels.Gateway, uuid.UUID) (string, error) { return "", issueErr },
	}
	svc := NewPlatformGatewayService(repo).WithCredentials(creds)

	resp, err := svc.RotateToken(context.Background(), gateway.UUID.String(), gatewayTestOUID)

	require.ErrorIs(t, err, issueErr)
	assert.Nil(t, resp)
	assert.Equal(t, created.UUID.String(), revoked)
}

// Revoking a token revokes the credential issued with it first.
func TestRevokeToken_RevokesItsWorkloadCredential(t *testing.T) {
	gateway := gatewayFixture("edge")
	token := &gwmodels.GatewayToken{UUID: uuid.New(), GatewayUUID: gateway.UUID, TokenPrefix: "p"}
	var order []string
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc:      func(string) (*gwmodels.Gateway, error) { return gateway, nil },
		GetTokenByUUIDFunc: func(string) (*gwmodels.GatewayToken, error) { return token, nil },
		RevokeTokenFunc:    func(string) error { order = append(order, "token"); return nil },
	}
	creds := &GatewayCredentialsMock{
		RevokeTokenFunc: func(_ context.Context, tokenID uuid.UUID) error {
			assert.Equal(t, token.UUID, tokenID)
			order = append(order, "credential")
			return nil
		},
	}
	svc := NewPlatformGatewayService(repo).WithCredentials(creds)

	require.NoError(t, svc.RevokeTokenByID(context.Background(), token.UUID.String(), gateway.UUID.String(), gatewayTestOUID))
	assert.Equal(t, []string{"credential", "token"}, order)
}

// Deleting a gateway revokes its controller's credentials; one that cannot be revoked keeps the gateway.
func TestDeleteGateway_RevokesItsWorkloadCredentials(t *testing.T) {
	gateway := gatewayFixture("edge")
	deleted := 0
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc:             func(string) (*gwmodels.Gateway, error) { return gateway, nil },
		HasGatewayDeploymentsFunc: func(string, string) (bool, error) { return false, nil },
		DeleteFunc:                func(string, string) error { deleted++; return nil },
	}
	revokeErr := errors.New("revoke failed")
	creds := &GatewayCredentialsMock{
		RevokeGatewayFunc: func(_ context.Context, gatewayID uuid.UUID) error {
			assert.Equal(t, gateway.UUID, gatewayID)
			return revokeErr
		},
	}
	svc := NewPlatformGatewayService(repo).WithCredentials(creds)

	require.ErrorIs(t, svc.DeleteGateway(context.Background(), gateway.UUID.String(), gatewayTestOUID), revokeErr)
	assert.Zero(t, deleted, "a gateway whose credentials are still live is not deleted")

	creds.RevokeGatewayFunc = func(context.Context, uuid.UUID) error { return nil }
	require.NoError(t, svc.DeleteGateway(context.Background(), gateway.UUID.String(), gatewayTestOUID))
	assert.Equal(t, 1, deleted)
	assert.Len(t, creds.RevokeGatewayCalls(), 2)
}

// A gateway-controller token names its gateway by subject, in its own organization only.
func TestVerifyWorkload(t *testing.T) {
	gateway := gatewayFixture("edge")
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			if id == gateway.UUID.String() {
				return gateway, nil
			}
			return nil, gwerr.ErrGatewayNotFound
		},
	}
	svc := NewPlatformGatewayService(repo)
	wl := modkit.Workload{Module: "ai-gateway", Name: GatewayControllerWorkload, Subject: gateway.UUID.String(), OrgID: gatewayTestOUID}

	got, err := svc.VerifyWorkload(wl)
	require.NoError(t, err)
	assert.Equal(t, gateway.UUID, got.UUID)

	other := wl
	other.OrgID = "ou-other"
	_, err = svc.VerifyWorkload(other)
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound, "another organization's token")
	other = wl
	other.Subject = uuid.NewString()
	_, err = svc.VerifyWorkload(other)
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound, "another gateway")
	other = wl
	other.Name = "observability-query"
	_, err = svc.VerifyWorkload(other)
	assert.Error(t, err, "another workload's token")
	other = wl
	other.Subject = "edge"
	_, err = svc.VerifyWorkload(other)
	assert.Error(t, err, "a subject that is not a gateway id")
}
