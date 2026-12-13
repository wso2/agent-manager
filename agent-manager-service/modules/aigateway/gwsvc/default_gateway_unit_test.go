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
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gatewaytoken"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

const seedOUID = "01900000-0000-7000-8000-000000000001"

func seedConfig(t *testing.T) (gwconfig.DefaultGateway, string) {
	t.Helper()
	token, err := gatewaytoken.New()
	require.NoError(t, err)
	return gwconfig.DefaultGateway{
		Name: "default", DisplayName: "Default AI Gateway", Vhost: "http://gw.localhost:19080",
		FunctionalityType: "BOTH", Token: token,
	}, token
}

func seedPlatform(t *testing.T) *gwtest.Core {
	t.Helper()
	return &gwtest.Core{
		DefaultOrg: seedOUID,
		GetEnvironmentFunc: func(_ context.Context, ouID, envName string) (*modkit.Environment, error) {
			assert.Equal(t, seedOUID, ouID)
			assert.Equal(t, gwmodels.DefaultEnvironmentName, envName)
			return &modkit.Environment{ID: uuid.NewString(), Name: envName}, nil
		},
	}
}

func TestDefaultGatewaySeederDisabledDoesNothing(t *testing.T) {
	// Every mock func is nil: any repository call panics.
	repo := &gwrepomocks.GatewayRepositoryMock{}
	s := NewDefaultGatewaySeeder(gwconfig.DefaultGateway{}, NewPlatformGatewayService(repo), repo,
		&gwtest.Core{}, discardLogger())
	require.NoError(t, s.Seed(context.Background()))
}

func TestDefaultGatewaySeederStoresTokenForExistingGateway(t *testing.T) {
	cfg, token := seedConfig(t)
	gw := &gwmodels.Gateway{UUID: uuid.New(), OUID: seedOUID, Name: "default", Vhost: cfg.Vhost}
	var stored *gwmodels.GatewayToken
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) { return gw, nil },
		GetActiveTokenByPrefixFunc: func(ctx context.Context, prefix string) (*gwmodels.GatewayToken, error) {
			return nil, gorm.ErrRecordNotFound
		},
		CreateTokenFunc: func(tok *gwmodels.GatewayToken) error { stored = tok; return nil },
	}
	s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo, seedPlatform(t), discardLogger())
	require.NoError(t, s.Seed(context.Background()))

	require.NotNil(t, stored)
	prefix, _ := gatewaytoken.Prefix(token)
	assert.Equal(t, prefix, stored.TokenPrefix)
	assert.Equal(t, gw.UUID, stored.GatewayUUID)
	assert.Equal(t, "active", stored.Status)
	assert.True(t, verifyToken(token, stored.TokenHash, stored.Salt), "the stored hash must verify the token")
	assert.NotContains(t, stored.TokenHash, token)
}

func TestDefaultGatewaySeederKeepsMatchingToken(t *testing.T) {
	cfg, token := seedConfig(t)
	gw := &gwmodels.Gateway{UUID: uuid.New(), OUID: seedOUID, Name: "default", Vhost: cfg.Vhost}
	salt, _ := generateSalt()
	existing := &gwmodels.GatewayToken{GatewayUUID: gw.UUID, TokenHash: hashToken(token, salt), Salt: hexOf(salt)}
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) { return gw, nil },
		GetActiveTokenByPrefixFunc: func(ctx context.Context, prefix string) (*gwmodels.GatewayToken, error) {
			return existing, nil
		},
		// CreateTokenFunc left nil: storing the token again would panic.
	}
	s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo, seedPlatform(t), discardLogger())
	require.NoError(t, s.Seed(context.Background()))
}

func TestDefaultGatewaySeederRefusesTokenOfAnotherGateway(t *testing.T) {
	cfg, token := seedConfig(t)
	gw := &gwmodels.Gateway{UUID: uuid.New(), OUID: seedOUID, Name: "default", Vhost: cfg.Vhost}
	salt, _ := generateSalt()
	other := &gwmodels.GatewayToken{GatewayUUID: uuid.New(), TokenHash: hashToken(token, salt), Salt: hexOf(salt)}
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) { return gw, nil },
		GetActiveTokenByPrefixFunc: func(ctx context.Context, prefix string) (*gwmodels.GatewayToken, error) {
			return other, nil
		},
	}
	s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo, seedPlatform(t), discardLogger())
	require.ErrorContains(t, s.Seed(context.Background()), "belongs to another token")
}

func TestDefaultGatewaySeederRegistersMissingGateway(t *testing.T) {
	cfg, _ := seedConfig(t)
	registered := &gwmodels.Gateway{UUID: uuid.New(), OUID: seedOUID, Name: "default", Vhost: cfg.Vhost}
	transactions := 0
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) {
			// Found only once the registration's transaction created it.
			if transactions == 0 {
				return nil, gwerr.ErrGatewayNotFound
			}
			return registered, nil
		},
		TransactionFunc: func(fn func(tx *gorm.DB) error) error { transactions++; return nil },
		GetActiveTokenByPrefixFunc: func(ctx context.Context, prefix string) (*gwmodels.GatewayToken, error) {
			return nil, gorm.ErrRecordNotFound
		},
		CreateTokenFunc: func(tok *gwmodels.GatewayToken) error {
			assert.Equal(t, registered.UUID, tok.GatewayUUID)
			return nil
		},
	}
	s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo, seedPlatform(t), discardLogger())
	require.NoError(t, s.Seed(context.Background()))
	assert.Equal(t, 1, transactions, "the gateway is registered once")
	assert.Len(t, repo.CreateTokenCalls(), 1)
}

func TestDefaultGatewaySeederRejectsMalformedToken(t *testing.T) {
	cfg, _ := seedConfig(t)
	cfg.Token = "not-a-token"
	repo := &gwrepomocks.GatewayRepositoryMock{}
	s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo, &gwtest.Core{}, discardLogger())
	require.ErrorContains(t, s.Seed(context.Background()), "default gateway token")
}

func hexOf(b []byte) string { return hex.EncodeToString(b) }

// thunderSeedRepo is a repository holding the default gateway, its token and the given
// identity providers, recording what the seeder upserts.
func thunderSeedRepo(gw *gwmodels.Gateway, providers []gwmodels.GatewayIdentityProvider,
	upserted *[]*gwmodels.GatewayIdentityProvider,
) *gwrepomocks.GatewayRepositoryMock {
	return &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) { return gw, nil },
		GetActiveTokenByPrefixFunc: func(ctx context.Context, prefix string) (*gwmodels.GatewayToken, error) {
			return nil, gorm.ErrRecordNotFound
		},
		CreateTokenFunc: func(tok *gwmodels.GatewayToken) error { return nil },
		ListIdentityProvidersByGatewayFunc: func(gatewayID string) ([]gwmodels.GatewayIdentityProvider, error) {
			return providers, nil
		},
		UpsertIdentityProviderFunc: func(p *gwmodels.GatewayIdentityProvider) error {
			*upserted = append(*upserted, p)
			return nil
		},
	}
}

func TestDefaultGatewayRegistersUnderTheCoreDefaultOrg(t *testing.T) {
	cfg, _ := seedConfig(t)
	registered := &gwmodels.Gateway{UUID: uuid.New(), OUID: "ou-x", Name: "default", Vhost: cfg.Vhost}
	var orgs []string
	created := false
	repo := &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) {
			orgs = append(orgs, ouID)
			if !created {
				return nil, gwerr.ErrGatewayNotFound
			}
			return registered, nil
		},
		// The gateway exists once the registration's transaction ran.
		TransactionFunc: func(fn func(tx *gorm.DB) error) error { created = true; return nil },
		GetActiveTokenByPrefixFunc: func(ctx context.Context, prefix string) (*gwmodels.GatewayToken, error) {
			return nil, gorm.ErrRecordNotFound
		},
		CreateTokenFunc: func(tok *gwmodels.GatewayToken) error { return nil },
	}
	var envOrg string
	core := &gwtest.Core{
		DefaultOrg: "ou-x",
		GetEnvironmentFunc: func(_ context.Context, ouID, envName string) (*modkit.Environment, error) {
			envOrg = ouID
			return &modkit.Environment{ID: uuid.NewString(), Name: envName}, nil
		},
	}
	s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo, core, discardLogger())
	require.NoError(t, s.Seed(context.Background()))
	assert.Equal(t, "ou-x", envOrg)
	require.NotEmpty(t, orgs)
	for _, o := range orgs {
		assert.Equal(t, "ou-x", o)
	}
}

func TestThunderKeyManagerComesFromTheCore(t *testing.T) {
	cfg, _ := seedConfig(t)
	idp := modkit.IdentityProvider{Issuer: "http://thunder:8080", JWKSURL: "http://thunder:8080/oauth2/jwks"}
	gw := &gwmodels.Gateway{UUID: uuid.New(), OUID: seedOUID, Name: "default", Vhost: cfg.Vhost}
	platform := func(t *testing.T, idp modkit.IdentityProvider) *gwtest.Core {
		t.Helper()
		core := seedPlatform(t)
		core.IdP = idp
		return core
	}
	issuer := func(issuer string) gwmodels.GatewayIdentityProvider {
		return gwmodels.GatewayIdentityProvider{
			Name: gwmodels.ThunderKeyManagerIdentityProviderName, Issuer: issuer, JWKSUri: idp.JWKSURL,
			Type: gwmodels.IdentityProviderTypeSystem,
		}
	}

	t.Run("recorded as a system provider when missing", func(t *testing.T) {
		var upserted []*gwmodels.GatewayIdentityProvider
		repo := thunderSeedRepo(gw, nil, &upserted)
		s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo, platform(t, idp), discardLogger())
		require.NoError(t, s.Seed(context.Background()))

		require.Len(t, upserted, 1)
		p := upserted[0]
		assert.Equal(t, gw.UUID, p.GatewayUUID)
		assert.Equal(t, "ThunderKeyManager", p.Name)
		assert.Equal(t, idp.Issuer, p.Issuer)
		assert.Equal(t, idp.JWKSURL, p.JWKSUri)
		assert.Equal(t, gwmodels.IdentityProviderTypeSystem, p.Type)
	})

	t.Run("a matching record is kept", func(t *testing.T) {
		var upserted []*gwmodels.GatewayIdentityProvider
		repo := thunderSeedRepo(gw, []gwmodels.GatewayIdentityProvider{issuer(idp.Issuer)}, &upserted)
		s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo, platform(t, idp), discardLogger())
		require.NoError(t, s.Seed(context.Background()))
		assert.Empty(t, upserted)
	})

	t.Run("a changed issuer is updated", func(t *testing.T) {
		var upserted []*gwmodels.GatewayIdentityProvider
		repo := thunderSeedRepo(gw, []gwmodels.GatewayIdentityProvider{issuer("http://old-idp")}, &upserted)
		s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo, platform(t, idp), discardLogger())
		require.NoError(t, s.Seed(context.Background()))
		require.Len(t, upserted, 1)
		assert.Equal(t, idp.Issuer, upserted[0].Issuer)
	})

	t.Run("nothing is recorded without an issuer", func(t *testing.T) {
		var upserted []*gwmodels.GatewayIdentityProvider
		repo := thunderSeedRepo(gw, nil, &upserted)
		s := NewDefaultGatewaySeeder(cfg, NewPlatformGatewayService(repo), repo,
			platform(t, modkit.IdentityProvider{}), discardLogger())
		require.NoError(t, s.Seed(context.Background()))
		assert.Empty(t, upserted)
		assert.Empty(t, repo.ListIdentityProvidersByGatewayCalls())
	})
}
