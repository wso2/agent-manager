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
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// newGateway builds a fully populated Gateway fixture with the given functionality
// role and active status. Every field is set explicitly (exhaustruct covers models.*).
func newGateway(t *testing.T, role string, active bool) *gwmodels.Gateway {
	t.Helper()
	id := uuid.New()
	now := time.Now()
	return &gwmodels.Gateway{
		UUID:        id,
		OUID:        "org",
		Name:        "gateway-" + id.String(),
		DisplayName: "Gateway " + id.String(),
		Description: "test gateway fixture",
		Properties:  map[string]interface{}{},
		Manifest:    map[string]interface{}{},
		Vhost:       "vhost-" + id.String() + ".example.com",
		// Seeded so internal-URL consumers resolve a real address instead of failing closed.
		RuntimeURL:               "http://gateway-" + id.String() + ".acme-dev:22893",
		IsCritical:               false,
		GatewayFunctionalityType: role,
		IsActive:                 active,
		CreatedAt:                now,
		UpdatedAt:                now,
	}
}

// gatewayFixtureRepo returns a GatewayRepositoryMock whose ListWithFilters actually
// applies EnvironmentID and FunctionalityTypeIn the way the real SQL does. Returning the
// fixture verbatim would make every no-fallback assertion pass vacuously.
func gatewayFixtureRepo(t *testing.T, envUUID string, gateways []*gwmodels.Gateway) *gwrepomocks.GatewayRepositoryMock {
	t.Helper()
	byUUID := map[string]*gwmodels.Gateway{}
	for _, gw := range gateways {
		byUUID[gw.UUID.String()] = gw
	}
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(f gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			out := []*gwmodels.Gateway{}
			for _, gw := range gateways {
				if f.EnvironmentID != nil && *f.EnvironmentID != envUUID {
					continue
				}
				if f.FunctionalityType != nil && gw.GatewayFunctionalityType != *f.FunctionalityType {
					continue
				}
				if len(f.FunctionalityTypeIn) > 0 && !slices.Contains(f.FunctionalityTypeIn, gw.GatewayFunctionalityType) {
					continue
				}
				if f.Status != nil && gw.IsActive != *f.Status {
					continue
				}
				out = append(out, gw)
			}
			if f.Limit > 0 && len(out) > f.Limit {
				out = out[:f.Limit]
			}
			return out, nil
		},
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) {
			for _, gw := range gateways {
				if gw.Name == name && gw.OUID == ouID {
					return gw, nil
				}
			}
			return nil, gwerr.ErrGatewayNotFound
		},
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			gw, ok := byUUID[id]
			if !ok {
				return nil, gorm.ErrRecordNotFound
			}
			return gw, nil
		},
		EnvironmentMappingExistsFunc: func(gatewayID, environmentID string) (bool, error) {
			_, ok := byUUID[gatewayID]
			return ok && environmentID == envUUID, nil
		},
		GetEnvironmentMappingsByGatewayIDFunc: func(gatewayID string) ([]gwmodels.GatewayEnvironmentMapping, error) {
			gw, ok := byUUID[gatewayID]
			if !ok {
				return nil, nil
			}
			return []gwmodels.GatewayEnvironmentMapping{{GatewayUUID: gw.UUID, EnvironmentUUID: uuid.MustParse(envUUID)}}, nil
		},
	}
	repo.WithTxFunc = func(*gorm.DB) gwrepo.GatewayRepository { return repo }
	return repo
}

func TestResolveEgressGatewayForEnvironment(t *testing.T) {
	env := uuid.New()
	both := newGateway(t, gwmodels.GatewayRoleBoth, true)
	egress := newGateway(t, gwmodels.GatewayRoleEgress, true)
	ingress := newGateway(t, gwmodels.GatewayRoleIngress, true)
	inactiveEgress := newGateway(t, gwmodels.GatewayRoleEgress, false)
	selfHosted := newGateway(t, gwmodels.GatewayRoleEgress, true)
	selfHosted.Hosting = gwmodels.GatewayHostingSelfHosted

	t.Run("managed both plus self-hosted, none named, picks managed", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, selfHosted})
		got, err := resolveEgressGatewayForEnvironment(repo, "org", env, nil)
		require.NoError(t, err)
		require.Equal(t, both.UUID, got.UUID)
	})

	t.Run("only self-hosted, none named, has no egress target and says to name one", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{selfHosted})
		_, err := resolveEgressGatewayForEnvironment(repo, "org", env, nil)
		require.ErrorIs(t, err, errNoEgressGatewayForEnvironment)
		require.ErrorIs(t, err, errOnlySelfHostedEgress)
	})

	t.Run("naming a self-hosted gateway selects it", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, selfHosted})
		id := selfHosted.UUID.String()
		got, err := resolveEgressGatewayForEnvironment(repo, "org", env, &id)
		require.NoError(t, err)
		require.Equal(t, selfHosted.UUID, got.UUID)
	})

	t.Run("two managed plus self-hosted stays ambiguous", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, egress, selfHosted})
		_, err := resolveEgressGatewayForEnvironment(repo, "org", env, nil)
		require.ErrorIs(t, err, errAmbiguousEgressGateway)
	})

	t.Run("exactly one egress-capable is inferred", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{ingress, egress})
		got, err := resolveEgressGatewayForEnvironment(repo, "org", env, nil)
		require.NoError(t, err)
		require.Equal(t, egress.UUID, got.UUID)
	})

	t.Run("an inactive egress gateway is still a candidate", func(t *testing.T) {
		// is_active is WebSocket liveness and flaps; delivery is durable through the
		// event hub, so selection must not depend on it.
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{ingress, inactiveEgress})
		got, err := resolveEgressGatewayForEnvironment(repo, "org", env, nil)
		require.NoError(t, err)
		require.Equal(t, inactiveEgress.UUID, got.UUID)
	})

	t.Run("two egress-capable and none named is ambiguous", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, egress})
		_, err := resolveEgressGatewayForEnvironment(repo, "org", env, nil)
		require.ErrorIs(t, err, errAmbiguousEgressGateway)
	})

	t.Run("ambiguity fires regardless of is_active", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, inactiveEgress})
		_, err := resolveEgressGatewayForEnvironment(repo, "org", env, nil)
		require.ErrorIs(t, err, errAmbiguousEgressGateway)
	})

	t.Run("ingress-only environment has no egress target", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{ingress})
		_, err := resolveEgressGatewayForEnvironment(repo, "org", env, nil)
		require.ErrorIs(t, err, errNoEgressGatewayForEnvironment)
	})

	t.Run("no gateways mapped at all is the tolerated condition", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), nil)
		_, err := resolveEgressGatewayForEnvironment(repo, "org", env, nil)
		require.ErrorIs(t, err, errNoGatewayForEnvironment)
	})

	t.Run("naming a valid candidate selects it", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, egress})
		id := egress.UUID.String()
		got, err := resolveEgressGatewayForEnvironment(repo, "org", env, &id)
		require.NoError(t, err)
		require.Equal(t, egress.UUID, got.UUID)
	})

	t.Run("naming an ingress-only gateway is invalid", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{ingress, egress})
		id := ingress.UUID.String()
		_, err := resolveEgressGatewayForEnvironment(repo, "org", env, &id)
		require.ErrorIs(t, err, errInvalidEgressGateway)
	})
}

func TestResolveEgressGatewayForArtifact(t *testing.T) {
	env := uuid.New()
	both := newGateway(t, gwmodels.GatewayRoleBoth, true)
	egress := newGateway(t, gwmodels.GatewayRoleEgress, true)

	t.Run("anchors to the existing deployment in a two-egress environment", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, egress})
		got, err := resolveEgressGatewayForArtifact(repo, "org", env, []string{both.UUID.String()}, nil)
		require.NoError(t, err)
		require.Equal(t, both.UUID, got.UUID)
	})

	t.Run("falls through to inference only when the artifact has no deployment", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, egress})
		_, err := resolveEgressGatewayForArtifact(repo, "org", env, nil, nil)
		require.ErrorIs(t, err, errAmbiguousEgressGateway)
	})

	t.Run("naming the artifact's current gateway is a no-op, not an error", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, egress})
		id := both.UUID.String()
		got, err := resolveEgressGatewayForArtifact(repo, "org", env, []string{id}, &id)
		require.NoError(t, err)
		require.Equal(t, both.UUID, got.UUID)
	})

	t.Run("naming a different gateway than the existing deployment is placement-fixed", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, egress})
		other := egress.UUID.String()
		_, err := resolveEgressGatewayForArtifact(repo, "org", env, []string{both.UUID.String()}, &other)
		require.ErrorIs(t, err, errPlacementFixed)
	})

	// A swallowed anchor-lookup error would fall through to environment-only selection,
	// where the caller's conflicting gatewayId validates cleanly and dual-homes the binding
	// errPlacementFixed exists to prevent. Both lookups therefore surface the error.
	errLookupFailed := errors.New("connection refused")

	t.Run("a failed mapping lookup never degrades into environment-only selection", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, egress})
		repo.EnvironmentMappingExistsFunc = func(string, string) (bool, error) {
			return false, errLookupFailed
		}
		other := egress.UUID.String()
		_, err := resolveEgressGatewayForArtifact(repo, "org", env, []string{both.UUID.String()}, &other)
		require.ErrorIs(t, err, errLookupFailed)
	})

	t.Run("a failed anchor load never degrades into environment-only selection", func(t *testing.T) {
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{both, egress})
		repo.GetByUUIDFunc = func(string) (*gwmodels.Gateway, error) {
			return nil, errLookupFailed
		}
		other := egress.UUID.String()
		_, err := resolveEgressGatewayForArtifact(repo, "org", env, []string{both.UUID.String()}, &other)
		require.ErrorIs(t, err, errLookupFailed)
	})

	t.Run("a deleted anchor gateway still falls through to environment-only selection", func(t *testing.T) {
		// Distinguishes an absent anchor from a failed lookup: the deployment row is stale
		// (gateway soft-deleted, so GetByUUID reports not-found) and selection must proceed.
		deleted := uuid.New().String()
		repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{egress})
		repo.EnvironmentMappingExistsFunc = func(gatewayID, environmentID string) (bool, error) {
			return gatewayID == deleted && environmentID == env.String(), nil
		}
		got, err := resolveEgressGatewayForArtifact(repo, "org", env, []string{deleted}, nil)
		require.NoError(t, err)
		require.Equal(t, egress.UUID, got.UUID)
	})
}

// gatewayRepoWithEnvMappings extends gatewayFixtureRepo with
// GetEnvironmentMappingsByGatewayIDFunc, keyed by gateway UUID string.
func gatewayRepoWithEnvMappings(
	t *testing.T, gateways []*gwmodels.Gateway, envMappings map[string][]uuid.UUID,
) *gwrepomocks.GatewayRepositoryMock {
	t.Helper()
	repo := gatewayFixtureRepo(t, "", gateways)
	repo.GetEnvironmentMappingsByGatewayIDFunc = func(gatewayID string) ([]gwmodels.GatewayEnvironmentMapping, error) {
		envs := envMappings[gatewayID]
		out := make([]gwmodels.GatewayEnvironmentMapping, 0, len(envs))
		for _, envUUID := range envs {
			out = append(out, gwmodels.GatewayEnvironmentMapping{
				GatewayUUID:     uuid.MustParse(gatewayID),
				EnvironmentUUID: envUUID,
			})
		}
		return out, nil
	}
	return repo
}

func TestValidateEgressPlacement(t *testing.T) {
	envA := uuid.New()
	envB := uuid.New()

	t.Run("ingress-only gateway is rejected regardless of existing deployments", func(t *testing.T) {
		ingress := newGateway(t, gwmodels.GatewayRoleIngress, true)
		repo := gatewayRepoWithEnvMappings(t, []*gwmodels.Gateway{ingress}, nil)
		err := validateEgressPlacement(repo, ingress, nil)
		require.ErrorIs(t, err, errInvalidEgressGateway)
		require.ErrorContains(t, err, fmt.Sprintf("gateway %q is designated for ingress only", ingress.Name))
	})

	t.Run("no existing deployments short-circuits without consulting env mappings", func(t *testing.T) {
		egress := newGateway(t, gwmodels.GatewayRoleEgress, true)
		repo := gatewayRepoWithEnvMappings(t, []*gwmodels.Gateway{egress}, nil)
		err := validateEgressPlacement(repo, egress, nil)
		require.NoError(t, err)
	})

	t.Run("idempotent redeploy to the same gateway passes", func(t *testing.T) {
		egress := newGateway(t, gwmodels.GatewayRoleEgress, true)
		repo := gatewayRepoWithEnvMappings(t, []*gwmodels.Gateway{egress}, map[string][]uuid.UUID{
			egress.UUID.String(): {envA},
		})
		err := validateEgressPlacement(repo, egress, []string{egress.UUID.String()})
		require.NoError(t, err)
	})

	t.Run("same-environment clash with a different gateway is placement-fixed", func(t *testing.T) {
		target := newGateway(t, gwmodels.GatewayRoleEgress, true)
		existing := newGateway(t, gwmodels.GatewayRoleEgress, true)
		repo := gatewayRepoWithEnvMappings(t, []*gwmodels.Gateway{target, existing}, map[string][]uuid.UUID{
			target.UUID.String():   {envA},
			existing.UUID.String(): {envA},
		})
		err := validateEgressPlacement(repo, target, []string{existing.UUID.String()})
		require.ErrorIs(t, err, errPlacementFixed)
		require.ErrorContains(t, err, fmt.Sprintf("already deployed to gateway %q, which belongs to the same environment as gateway %q",
			existing.Name, target.Name), "the refusal names both gateways by handle")
	})

	t.Run("disjoint-environment second deployment passes", func(t *testing.T) {
		target := newGateway(t, gwmodels.GatewayRoleEgress, true)
		existing := newGateway(t, gwmodels.GatewayRoleEgress, true)
		repo := gatewayRepoWithEnvMappings(t, []*gwmodels.Gateway{target, existing}, map[string][]uuid.UUID{
			target.UUID.String():   {envB},
			existing.UUID.String(): {envA},
		})
		err := validateEgressPlacement(repo, target, []string{existing.UUID.String()})
		require.NoError(t, err)
	})
}

func TestPlacedAnchor(t *testing.T) {
	env := uuid.New()
	selfHosted := func() *gwmodels.Gateway {
		gw := newGateway(t, gwmodels.GatewayRoleBoth, true)
		gw.Hosting = gwmodels.GatewayHostingSelfHosted
		return gw
	}
	s1, s2 := selfHosted(), selfHosted()
	m1 := newGateway(t, gwmodels.GatewayRoleBoth, true)
	repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{s1, m1, s2})
	deleted := uuid.NewString()
	ids := func(gws ...*gwmodels.Gateway) []string {
		out := []string{deleted}
		for _, gw := range gws {
			out = append(out, gw.UUID.String())
		}
		return out
	}

	t.Run("any hosting takes the first mapped gateway", func(t *testing.T) {
		got, err := placedAnchor(repo, env, ids(s1, m1), anyHosting)
		require.NoError(t, err)
		assert.Equal(t, s1.UUID, got.UUID)
	})

	t.Run("managed only skips self-hosted gateways", func(t *testing.T) {
		got, err := placedAnchor(repo, env, ids(s1, m1), managedOnly)
		require.NoError(t, err)
		assert.Equal(t, m1.UUID, got.UUID)

		got, err = placedAnchor(repo, env, ids(s1, s2), managedOnly)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	// External agents may use a self-hosted placement, but a managed one in the same environment wins.
	t.Run("managed first prefers a managed gateway, else the first self-hosted one", func(t *testing.T) {
		got, err := placedAnchor(repo, env, ids(s1, s2, m1), managedFirst)
		require.NoError(t, err)
		assert.Equal(t, m1.UUID, got.UUID)

		got, err = placedAnchor(repo, env, ids(s2, s1), managedFirst)
		require.NoError(t, err)
		assert.Equal(t, s2.UUID, got.UUID)
	})

	t.Run("gateways not mapped to the environment are skipped", func(t *testing.T) {
		got, err := placedAnchor(repo, uuid.New(), ids(s1, m1), anyHosting)
		require.NoError(t, err)
		assert.Nil(t, got)
	})
}

// An agent's or monitor's proxy runs in OpenChoreo, so its URL may never point at a self-hosted gateway, and a
// self-hosted placement must not be swapped for another gateway it isn't on.
func TestOwnGateway_PlatformAgentRefusesSelfHostedPlacement(t *testing.T) {
	env := uuid.New()
	selfHosted := newGateway(t, gwmodels.GatewayRoleEgress, true)
	selfHosted.Hosting = gwmodels.GatewayHostingSelfHosted
	managed := newGateway(t, gwmodels.GatewayRoleEgress, true)
	repo := gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{selfHosted, managed})

	t.Run("placed on a self-hosted gateway", func(t *testing.T) {
		got, err := platformAgentPolicy.ownGateway(repo, "org", env, []string{selfHosted.UUID.String()})

		require.ErrorIs(t, err, errSelfHostedAnchor)
		assert.Nil(t, got)
	})

	t.Run("placed on a managed gateway", func(t *testing.T) {
		got, err := platformAgentPolicy.ownGateway(repo, "org", env, []string{managed.UUID.String()})

		require.NoError(t, err)
		assert.Equal(t, managed.UUID, got.UUID)
	})
}
