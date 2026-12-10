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

package gwsvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// ModelTargetKeys keeps the credential each Model presents to a provider it reaches through the provider's own,
// API-key-secured route: a provider key issued for the Model, as an agent's LLM proxy gets one. The plaintext is
// kept in the module's secret store; the rendered Model carries its path, resolved when the gateway fetches it.
type ModelTargetKeys struct {
	db           *gorm.DB
	providerKeys *LLMProviderAPIKeyService
	secrets      modkit.Secrets
}

// NewModelTargetKeys creates the Model target credential keeper.
func NewModelTargetKeys(db *gorm.DB, providerKeys *LLMProviderAPIKeyService, secrets modkit.Secrets) *ModelTargetKeys {
	return &ModelTargetKeys{db: db, providerKeys: providerKeys, secrets: secrets}
}

// modelTargetSecret is the path of the credential Model m presents to provider p.
func modelTargetSecret(modelID, providerID uuid.UUID) string {
	return "models/" + modelID.String() + "/providers/" + providerID.String() + "/upstream-auth"
}

// modelTargetKeyName is the name of the provider key a Model is issued.
func modelTargetKeyName(m *gwmodels.Model) string { return "model-" + m.Configuration.Handle }

// routedSecured is the header a Model sends a provider's route, when the provider has its own route secured with
// API keys.
func routedSecured(p *gwmodels.LLMProvider) (string, bool) {
	if p.Configuration.ExposureOrDefault() != gwmodels.LLMProviderExposureRoute || !isAPIKeyAuthEnabled(p.Configuration.Security) {
		return "", false
	}
	header, err := providerUpstreamAPIKeyAuth(p)
	if err != nil {
		return "", false
	}
	return header, true
}

func (k *ModelTargetKeys) providers(ctx context.Context, ouID string, m *gwmodels.Model) (map[uuid.UUID]*gwmodels.LLMProvider, error) {
	repo := gwrepo.NewLLMProviderRepo(gwtx.Or(ctx, k.db), nil)
	out := map[uuid.UUID]*gwmodels.LLMProvider{}
	for _, id := range modelProviderIDs(m) {
		p, err := repo.GetByUUID(id.String(), ouID)
		if err != nil {
			return nil, fmt.Errorf("failed to get provider %s: %w", id, err)
		}
		out[id] = p
	}
	return out, nil
}

// Credentials returns the credential to render for each target on a routed, secured provider.
func (k *ModelTargetKeys) Credentials(ctx context.Context, m *gwmodels.Model, _ map[uuid.UUID]gwmodels.ModelProviderRef) (map[int]*ModelTargetAuth, error) {
	providers, err := k.providers(ctx, m.OrgID, m)
	if err != nil {
		return nil, err
	}
	out := map[int]*ModelTargetAuth{}
	for _, t := range m.Targets {
		header, ok := routedSecured(providers[t.ProviderID])
		if !ok {
			continue
		}
		out[t.Position] = &ModelTargetAuth{Type: gwmodels.AuthTypeAPIKey, Header: header, SecretRef: modelTargetSecret(m.UUID, t.ProviderID)}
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
	store := k.secrets
	for id, p := range providers {
		if _, ok := routedSecured(p); !ok {
			continue
		}
		path := modelTargetSecret(m.UUID, id)
		if _, err := store.Get(ctx, ouID, path); err == nil {
			continue
		} else if !errors.Is(err, modkit.ErrNotFound) {
			return fmt.Errorf("failed to read the model's credential for provider %s: %w", p.Configuration.Handle, err)
		}
		name := modelTargetKeyName(m)
		// No credential is kept, but a key of this name may be left on the provider (a credential that was never
		// stored, or was removed). Revoke it first, so the create below isn't a same-name replace the gateways refuse.
		if _, err := gwrepo.NewAPIKeyRepo(k.db).GetByArtifactAndName(id.String(), name); err == nil {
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
		if err := store.Put(ctx, ouID, path, key.APIKey); err != nil {
			return fmt.Errorf("failed to keep the model's credential: %w", err)
		}
	}
	return nil
}

// Revoke revokes the keys the Model was issued on providers not in keep, and drops their secrets.
func (k *ModelTargetKeys) Revoke(ctx context.Context, ouID string, m *gwmodels.Model, keep map[uuid.UUID]bool) {
	for _, id := range modelProviderIDs(m) {
		if keep[id] {
			continue
		}
		path := modelTargetSecret(m.UUID, id)
		if _, err := k.secrets.Get(ctx, ouID, path); err != nil {
			continue
		}
		if err := k.providerKeys.RevokeAPIKey(ctx, ouID, id.String(), modelTargetKeyName(m)); err != nil {
			slog.Warn("Failed to revoke a model's provider key", "model", m.Configuration.Handle, "provider", id, "error", err)
		}
		if err := k.secrets.Delete(ctx, ouID, path); err != nil {
			slog.Warn("Failed to delete a model's provider credential", "model", m.Configuration.Handle, "provider", id, "error", err)
		}
	}
}

// deployModelsOnlyProviders deploys, in tx, the Models-only providers the Model targets that are not yet on the
// gateway: they have no route of their own, so nothing else deploys them.
func deployModelsOnlyProviders(
	ctx context.Context, tx *gorm.DB, core *reconcile.Core, deployments gwrepo.DeploymentRepository,
	ouID string, providers map[uuid.UUID]gwmodels.ModelProviderRef, gateway uuid.UUID,
) error {
	for id, p := range providers {
		if p.Exposure != gwmodels.LLMProviderExposureNone {
			continue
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
		placement := gwmodels.Placement{
			ArtifactRef: gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: id, Kind: gwmodels.KindLLMProvider, Handle: p.Handle},
			GatewayUUID: gateway,
		}
		if _, err := core.Deploy(ctx, tx, placement); err != nil {
			return fmt.Errorf("failed to deploy provider %s with the model: %w", p.Handle, err)
		}
	}
	return nil
}
