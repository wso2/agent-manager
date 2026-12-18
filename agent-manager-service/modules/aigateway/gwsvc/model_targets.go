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
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ModelTargetKeys keeps the credential each Model presents to a provider it reaches through the provider's own,
// API-key-secured route: a provider key issued for the Model, as an agent's LLM proxy gets one. The plaintext is
// kept in the module's secret store; the rendered Model carries its path, resolved when the gateway fetches it.
type ModelTargetKeys struct {
	db           *gorm.DB
	core         modkit.CoreAPI
	providerKeys *LLMProviderAPIKeyService
	secrets      modkit.Secrets
}

// NewModelTargetKeys creates the Model target credential keeper.
func NewModelTargetKeys(db *gorm.DB, core modkit.CoreAPI, providerKeys *LLMProviderAPIKeyService, secrets modkit.Secrets) *ModelTargetKeys {
	return &ModelTargetKeys{db: db, core: core, providerKeys: providerKeys, secrets: secrets}
}

// modelTargetSecret is the path of the credential Model m presents to provider p.
func modelTargetSecret(modelID, providerID uuid.UUID) string {
	return "models/" + modelID.String() + "/providers/" + providerID.String() + "/upstream-auth"
}

// modelTargetKeyName is the name of the provider key a Model is issued.
func modelTargetKeyName(m *gwmodels.Model) string { return "model-" + m.Handle() }

// routedSecured is the header a Model sends a provider's route, when the provider has its own route secured with
// API keys.
func routedSecured(p *gwmodels.LLMProvider) (string, bool) {
	if p == nil || !p.HasGatewayConfig() || p.Configuration.ExposureOrDefault() != gwmodels.LLMProviderExposureRoute ||
		!isAPIKeyAuthEnabled(p.Configuration.Security) {
		return "", false
	}
	header, err := providerUpstreamAPIKeyAuth(p)
	if err != nil {
		return "", false
	}
	return header, true
}

func (k *ModelTargetKeys) providers(ctx context.Context, ouID string, m *gwmodels.Model) (map[uuid.UUID]*gwmodels.LLMProvider, error) {
	repo := gwrepo.NewLLMProviderRepo(gwtx.Or(ctx, k.db), k.core)
	out := map[uuid.UUID]*gwmodels.LLMProvider{}
	for _, id := range m.ProviderIDs() {
		p, err := repo.GetByUUID(ctx, id.String(), ouID)
		if err != nil {
			return nil, fmt.Errorf("failed to get provider %s: %w", id, err)
		}
		out[id] = p
	}
	return out, nil
}

// Credentials returns the credential to render for each target on a routed, secured provider.
func (k *ModelTargetKeys) Credentials(ctx context.Context, m *gwmodels.Model) (map[int]*ModelTargetAuth, error) {
	providers, err := k.providers(ctx, m.OrgID, m)
	if err != nil {
		return nil, err
	}
	out := map[int]*ModelTargetAuth{}
	for i, t := range m.Core.Targets {
		id, err := uuid.Parse(t.ProviderID)
		if err != nil {
			continue
		}
		header, ok := routedSecured(providers[id])
		if !ok {
			continue
		}
		out[i] = &ModelTargetAuth{Type: gwmodels.AuthTypeAPIKey, Header: header, SecretRef: modelTargetSecret(m.UUID, id)}
	}
	return out, nil
}

// Ensure issues a provider key for each routed, secured provider the Model targets that has none yet, and keeps it
// in the secret store. It runs before the deploy's transaction: issuing a key writes and broadcasts on its own.
func (k *ModelTargetKeys) Ensure(ctx context.Context, ouID string, m *gwmodels.Model) error {
	providers, err := k.providers(ctx, ouID, m)
	if err != nil {
		return err
	}
	for id, p := range providers {
		if _, ok := routedSecured(p); !ok {
			continue
		}
		path := modelTargetSecret(m.UUID, id)
		if _, err := k.secrets.Get(ctx, ouID, path); err == nil {
			continue
		} else if !errors.Is(err, modkit.ErrNotFound) {
			return fmt.Errorf("failed to read the model's credential for provider %s: %w", p.Configuration.Handle, err)
		}
		name := modelTargetKeyName(m)
		// No credential is kept, but a key of this name may be left on the provider (a credential that was never
		// stored, or was removed). Revoke it first, so the create below isn't a same-name replace the gateways refuse.
		if existing, err := gwrepo.NewAPIKeyRepo(k.db).GetByArtifactAndName(id.String(), name); err == nil {
			// Only a key AMP issued for a Model is cleared; a user's key that took the name is left alone.
			if existing.Purpose != gwmodels.APIKeyPurposeConsoleManaged {
				return fmt.Errorf("%w: provider %s has an API key named %s that the Model's key needs; rename or revoke it",
					gwerr.ErrModelNotOnGateway, p.Configuration.Handle, name)
			}
			if err := k.providerKeys.RevokeAPIKey(ctx, ouID, id.String(), name); err != nil {
				return fmt.Errorf("failed to clear a stale key on provider %s for the model: %w", p.Configuration.Handle, err)
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("failed to look up the model's key on provider %s: %w", p.Configuration.Handle, err)
		}
		key, err := k.providerKeys.CreateAPIKey(ctx, ouID, id.String(), &gwmodels.CreateAPIKeyRequest{
			Name: name, DisplayName: name, Purpose: gwmodels.APIKeyPurposeConsoleManaged,
		})
		if err != nil {
			return fmt.Errorf("failed to issue a key on provider %s for the model: %w", p.Configuration.Handle, err)
		}
		if err := k.secrets.Put(ctx, ouID, path, key.APIKey); err != nil {
			return fmt.Errorf("failed to keep the model's credential: %w", err)
		}
	}
	return nil
}

// Revoke revokes the keys the Model was issued on providers not in keep, and drops their secrets. The providers are
// the Model's targets and every provider that holds a key AMP issued the Model, so a target the Model dropped is
// revoked too. A secret is dropped only once its key is revoked, and the first failure is returned, so a retry
// finds what is left; a provider or key that is already gone counts as revoked.
func (k *ModelTargetKeys) Revoke(ctx context.Context, ouID string, m *gwmodels.Model, keep map[uuid.UUID]bool) error {
	name := modelTargetKeyName(m)
	ids := slices.Clone(m.ProviderIDs())
	var issued []gwmodels.StoredAPIKey
	if err := k.db.WithContext(ctx).Where("org_id = ? AND name = ? AND purpose = ?", ouID, name,
		gwmodels.APIKeyPurposeConsoleManaged).Find(&issued).Error; err != nil {
		return fmt.Errorf("failed to list the model's provider keys: %w", err)
	}
	for _, key := range issued {
		ids = append(ids, key.ArtifactUUID)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	for _, id := range slices.Compact(ids) {
		if keep[id] {
			continue
		}
		path := modelTargetSecret(m.UUID, id)
		_, serr := k.secrets.Get(ctx, ouID, path)
		if serr != nil && !errors.Is(serr, modkit.ErrNotFound) {
			return fmt.Errorf("failed to read the model's credential for provider %s: %w", id, serr)
		}
		hasKey := slices.ContainsFunc(issued, func(key gwmodels.StoredAPIKey) bool { return key.ArtifactUUID == id })
		if serr != nil && !hasKey {
			continue // nothing issued on this provider
		}
		if hasKey {
			err := k.providerKeys.RevokeAPIKey(ctx, ouID, id.String(), name)
			if err != nil && !errors.Is(err, gwerr.ErrLLMProviderNotFound) && !errors.Is(err, gwerr.ErrGatewayNotFound) {
				return fmt.Errorf("failed to revoke the model's key on provider %s: %w", id, err)
			}
		}
		if serr == nil {
			if err := k.secrets.Delete(ctx, ouID, path); err != nil && !errors.Is(err, modkit.ErrNotFound) {
				return fmt.Errorf("failed to delete the model's credential for provider %s: %w", id, err)
			}
		}
	}
	return nil
}

// deployModelsOnlyProviders deploys, in tx, the Models-only providers the Model targets that are not yet on the
// gateway: they have no route of their own, so they go where the Model goes.
func deployModelsOnlyProviders(
	ctx context.Context, tx *gorm.DB, core *reconcile.Core, deployments gwrepo.DeploymentRepository,
	ouID string, providers map[uuid.UUID]gwmodels.ModelProviderRef, gateway uuid.UUID,
) error {
	ids := make([]uuid.UUID, 0, len(providers))
	for id, p := range providers {
		if p.Exposure == gwmodels.LLMProviderExposureNone {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	for _, id := range ids {
		p := providers[id]
		// Held until the Model's own deploy commits, so a Model leaving the gateway can't take the provider off
		// under it (settleModelsOnlyProvider takes the same lock).
		if err := lockProviderArtifact(tx, ouID, id); err != nil {
			return err
		}
		placed, err := deployments.WithTx(tx).PlacedGateways(ctx, ouID, id)
		if err != nil {
			return fmt.Errorf("failed to list the provider's gateways: %w", err)
		}
		on := false
		for _, g := range placed {
			if g == gateway.String() {
				on = true
				break
			}
		}
		if on {
			continue
		}
		if _, err := core.Deploy(ctx, tx, modelsOnlyProviderPlacement(ouID, id, p.Handle, gateway)); err != nil {
			return fmt.Errorf("failed to deploy provider %s with the model: %w", p.Handle, err)
		}
	}
	return nil
}

// lockProviderArtifact locks the provider's artifact row for the rest of tx. A provider with no artifact has no
// gateway config, so nothing places it: that is not an error.
func lockProviderArtifact(tx *gorm.DB, ouID string, id uuid.UUID) error {
	err := dbx.LockRow(tx, gwmodels.Artifact{}.TableName(), "id", "org_id = ? AND id = ?", ouID, id)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("failed to lock provider %s: %w", id, err)
	}
	return nil
}

// SettleModelsOnlyProviders keeps each Models-only provider among providerIDs on exactly the gateways where a Model
// that targets it is placed: it is put on a gateway with the first such Model and taken off when the last one
// leaves. Only the placement changes; the provider and its gateway config stay for the next Model that uses it.
// Providers with a route of their own are left alone: users place those.
func (s *ModelDeploymentService) SettleModelsOnlyProviders(ctx context.Context, ouID string, providerIDs []uuid.UUID) error {
	if len(providerIDs) == 0 {
		return nil
	}
	providers, err := s.repo.Providers(ctx, ouID, providerIDs)
	if err != nil {
		return err
	}
	ids := slices.Clone(providerIDs)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	ids = slices.Compact(ids)
	var errs []error
	for _, id := range ids {
		p, ok := providers[id]
		if !ok || p.Exposure != gwmodels.LLMProviderExposureNone {
			continue
		}
		if err := s.settleModelsOnlyProvider(ctx, ouID, id, p); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// SettleAllModelsOnlyProviders settles every Models-only provider of the organization: after a Model change that may
// have dropped a target, whose provider is not known any more.
func (s *ModelDeploymentService) SettleAllModelsOnlyProviders(ctx context.Context, ouID string) error {
	ids, err := gwrepo.ModelsOnlyProviderIDs(ctx, s.repo.DB(), ouID)
	if err != nil {
		return err
	}
	return s.SettleModelsOnlyProviders(ctx, ouID, ids)
}

func (s *ModelDeploymentService) settleModelsOnlyProvider(ctx context.Context, ouID string, id uuid.UUID, p gwmodels.ModelProviderRef) error {
	err := s.tx(ctx, func(tx *gorm.DB) error {
		if err := lockProviderArtifact(tx, ouID, id); err != nil {
			return err
		}
		// Read under the lock a Model's deploy holds until it commits, so a Model that just went out with the
		// provider counts.
		using, err := s.repo.Core().ListModelsTargeting(ctx, ouID, id.String())
		if err != nil {
			return fmt.Errorf("failed to list the Models targeting provider %s: %w", p.Handle, err)
		}
		modelIDs := make([]uuid.UUID, 0, len(using))
		for _, m := range using {
			if mid, err := uuid.Parse(m.ID); err == nil {
				modelIDs = append(modelIDs, mid)
			}
		}
		wanted, err := gwrepo.GatewaysPlacingAny(ctx, tx, ouID, modelIDs)
		if err != nil {
			return err
		}
		placed, err := gwrepo.GatewaysPlacingAny(ctx, tx, ouID, []uuid.UUID{id})
		if err != nil {
			return fmt.Errorf("failed to list the provider's gateways: %w", err)
		}
		for _, g := range placed {
			if slices.Contains(wanted, g) {
				continue
			}
			gid, err := uuid.Parse(g)
			if err != nil {
				continue
			}
			err = s.core.Undeploy(ctx, tx, modelsOnlyProviderPlacement(ouID, id, p.Handle, gid))
			if err != nil && !errors.Is(err, gwerr.ErrDeploymentNotActive) {
				return fmt.Errorf("failed to take provider %s off gateway %s: %w", p.Handle, g, err)
			}
		}
		if !p.Deployable {
			return nil
		}
		// An import of the provider counts here: the gateway that owns it already has it.
		onGateway, err := s.deploymentRepo.WithTx(tx).PlacedGateways(ctx, ouID, id)
		if err != nil {
			return fmt.Errorf("failed to list the provider's gateways: %w", err)
		}
		for _, g := range wanted {
			if slices.Contains(onGateway, g) {
				continue
			}
			gid, err := uuid.Parse(g)
			if err != nil {
				continue
			}
			if _, err := s.core.Deploy(ctx, tx, modelsOnlyProviderPlacement(ouID, id, p.Handle, gid)); err != nil {
				return fmt.Errorf("failed to deploy provider %s with its Models: %w", p.Handle, err)
			}
		}
		return nil
	})
	return err
}

func modelsOnlyProviderPlacement(ouID string, id uuid.UUID, handle string, gateway uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: id, Kind: gwmodels.KindLLMProvider, Handle: handle},
		GatewayUUID: gateway,
	}
}
