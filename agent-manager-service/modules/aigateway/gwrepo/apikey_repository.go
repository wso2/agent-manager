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

package gwrepo

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"gorm.io/gorm"
)

// APIKeyRepository defines the interface for API key persistence
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/apikey_repository_mock.go . APIKeyRepository:APIKeyRepositoryMock
type APIKeyRepository interface {
	Upsert(key *gwmodels.StoredAPIKey) error
	Delete(artifactUUID, name string) error
	ListByArtifact(ctx context.Context, artifactUUID string) ([]gwmodels.StoredAPIKey, error)
	ListByArtifactKind(ouID, kind string) ([]gwmodels.StoredAPIKey, error)
	// ListByArtifactKindAndEnvs returns all active API keys for artifacts of any of the given kinds
	// whose handle encodes one of the supplied environment UUIDs (handle format: "project/agent/<envUUID>").
	// Used by the gateway bulk-sync path to scope agent keys to the gateway's own environments.
	ListByArtifactKindAndEnvs(ouID string, kinds []string, envUUIDs []string) ([]gwmodels.StoredAPIKey, error)
	// ListPermanentByArtifactKinds returns only user-managed (permanent) keys.
	// Used by the Credentials list so console-managed test keys stay hidden.
	ListPermanentByArtifactKinds(ouID string, kinds []string) ([]gwmodels.StoredAPIKey, error)
	// ListPermanentByAgentProxies returns the user-managed keys of the LLM proxies agent model
	// configurations map to the environment envID: the keys an agent's model configuration lists.
	ListPermanentByAgentProxies(ctx context.Context, ouID, envID string) ([]gwmodels.StoredAPIKey, error)
	// GetByArtifactAndName returns gorm.ErrRecordNotFound when no row matches.
	GetByArtifactAndName(artifactUUID, name string) (*gwmodels.StoredAPIKey, error)
	// ListByApplicationUUID returns all API keys whose artifact_uuid matches the given AI application UUID.
	// Used by the gateway bulk-sync path to populate per-application key bindings.
	ListByApplicationUUID(applicationUUID string) ([]gwmodels.StoredAPIKey, error)
	// ListActiveByArtifactTx returns the artifact's keys a gateway would still accept at now.
	ListActiveByArtifactTx(ctx context.Context, tx *gorm.DB, artifactUUID uuid.UUID, now time.Time) ([]gwmodels.StoredAPIKey, error)
}

// APIKeyRepo implements APIKeyRepository using GORM
type APIKeyRepo struct {
	db *gorm.DB
}

// NewAPIKeyRepo creates a new API key repository
func NewAPIKeyRepo(db *gorm.DB) *APIKeyRepo {
	return &APIKeyRepo{db: db}
}

// Upsert creates or updates an API key record
func (r *APIKeyRepo) Upsert(key *gwmodels.StoredAPIKey) error {
	if key.UUID == uuid.Nil {
		key.UUID = uuid.Must(uuid.NewV7())
	}
	// A key written without a purpose is a user's, as the column's default once made it.
	if key.Purpose == 0 {
		key.Purpose = gwmodels.APIKeyPurposeUserManaged
	}
	_, err := dbx.Upsert(r.db, key, func(db *gorm.DB) error {
		updates := map[string]any{
			"key_hash": key.APIKeyHash, "masked_key": key.MaskedAPIKey, "status": key.Status,
			"updated_at": key.UpdatedAt, "expires_at": key.ExpiresAt,
		}
		if key.DisplayName != "" {
			updates["display_name"] = key.DisplayName // an update that names none keeps the stored name
		}
		return db.Model(&gwmodels.StoredAPIKey{}).Where("artifact_id = ? AND name = ?", key.ArtifactUUID, key.Name).
			Updates(updates).Error
	})
	return err
}

// Delete removes an API key by artifact UUID and key name
func (r *APIKeyRepo) Delete(artifactUUID, name string) error {
	return r.db.Where("artifact_id = ? AND name = ?", artifactUUID, name).
		Delete(&gwmodels.StoredAPIKey{}).Error
}

// ListByArtifact returns all persisted API keys for a single artifact UUID.
func (r *APIKeyRepo) ListByArtifact(ctx context.Context, artifactUUID string) ([]gwmodels.StoredAPIKey, error) {
	var keys []gwmodels.StoredAPIKey
	err := r.db.WithContext(ctx).Where("artifact_id = ?", artifactUUID).Find(&keys).Error
	return keys, err
}

// ListByArtifactKind returns all active API keys for artifacts of a given kind (e.g., "LlmProvider", "LlmProxy").
// Used by the gateway bulk-sync path — must include test keys so the gateway can enforce them.
func (r *APIKeyRepo) ListByArtifactKind(ouID, kind string) ([]gwmodels.StoredAPIKey, error) {
	var keys []gwmodels.StoredAPIKey
	err := r.db.
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_api_keys.artifact_id = a.id").
		Where("a.org_id = ? AND a.kind = ?", ouID, kind).
		Find(&keys).Error
	return keys, err
}

// ListByArtifactKindAndEnvs returns all active API keys for artifacts whose handle ends with
// "/<envUUID>" for any of the provided environment UUIDs. Empty envUUIDs returns nil, nil.
func (r *APIKeyRepo) ListByArtifactKindAndEnvs(ouID string, kinds []string, envUUIDs []string) ([]gwmodels.StoredAPIKey, error) {
	if len(envUUIDs) == 0 {
		return nil, nil
	}
	query := r.db.
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_api_keys.artifact_id = a.id").
		Where("a.org_id = ? AND a.kind IN ?", ouID, kinds)

	// Build OR conditions matching the environment UUID suffix in the artifact handle.
	// Artifact handle format: "projectName/agentName/<environmentUUID>"
	orCond := r.db.Where("a.handle LIKE ?", "%/"+envUUIDs[0])
	for _, envUUID := range envUUIDs[1:] {
		orCond = orCond.Or("a.handle LIKE ?", "%/"+envUUID)
	}

	var keys []gwmodels.StoredAPIKey
	err := query.Where(orCond).Find(&keys).Error
	return keys, err
}

// ListPermanentByArtifactKinds returns only user-managed permanent keys.
func (r *APIKeyRepo) ListPermanentByArtifactKinds(ouID string, kinds []string) ([]gwmodels.StoredAPIKey, error) {
	var keys []gwmodels.StoredAPIKey
	err := r.db.
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_api_keys.artifact_id = a.id").
		Where("a.org_id = ? AND a.kind IN ? AND mod_ai_gateway_api_keys.purpose = ?",
			ouID, kinds, gwmodels.APIKeyPurposeUserManaged).
		Find(&keys).Error
	return keys, err
}

// ListPermanentByAgentProxies returns the user-managed keys of the LLM proxies that an agent model
// configuration maps to the environment envID.
func (r *APIKeyRepo) ListPermanentByAgentProxies(ctx context.Context, ouID, envID string) ([]gwmodels.StoredAPIKey, error) {
	var keys []gwmodels.StoredAPIKey
	err := r.db.WithContext(ctx).
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_api_keys.artifact_id = a.id").
		Where("a.org_id = ? AND a.kind = ? AND mod_ai_gateway_api_keys.purpose = ?"+
			" AND a.id IN (SELECT llm_proxy_id FROM mod_ai_gateway_agent_model_config_llm"+
			" WHERE org_id = ? AND environment_id = ?)",
			ouID, gwmodels.KindLLMProxy, gwmodels.APIKeyPurposeUserManaged, ouID, envID).
		Find(&keys).Error
	return keys, err
}

// GetByArtifactAndName returns gorm.ErrRecordNotFound when no row matches; other non-nil errors are real failures.
func (r *APIKeyRepo) GetByArtifactAndName(artifactUUID, name string) (*gwmodels.StoredAPIKey, error) {
	var key gwmodels.StoredAPIKey
	err := r.db.Where("artifact_id = ? AND name = ?", artifactUUID, name).First(&key).Error
	if err != nil {
		return nil, err
	}
	return &key, nil
}

// ListByApplicationUUID returns all API keys whose artifact_uuid matches the given AI application UUID.
func (r *APIKeyRepo) ListByApplicationUUID(applicationUUID string) ([]gwmodels.StoredAPIKey, error) {
	var keys []gwmodels.StoredAPIKey
	err := r.db.Where("artifact_id = ?", applicationUUID).Find(&keys).Error
	return keys, err
}

// ListActiveByArtifactTx returns the artifact's active keys that have not expired at now, oldest first. The rows are
// locked until tx commits, so a concurrent revoke waits for the keys tx publishes instead of racing them.
func (r *APIKeyRepo) ListActiveByArtifactTx(
	ctx context.Context, tx *gorm.DB, artifactUUID uuid.UUID, now time.Time,
) ([]gwmodels.StoredAPIKey, error) {
	const active = "artifact_id = ? AND status = 'active' AND (expires_at IS NULL OR expires_at > ?)"
	if _, err := dbx.LockRows(tx.WithContext(ctx), gwmodels.StoredAPIKey{}.TableName(), "status", active, artifactUUID, now); err != nil {
		return nil, err
	}
	var keys []gwmodels.StoredAPIKey
	err := tx.WithContext(ctx).
		Where(active, artifactUUID, now).
		Order("created_at, id").
		Find(&keys).Error
	return keys, err
}
