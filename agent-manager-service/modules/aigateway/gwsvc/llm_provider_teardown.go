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
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// An LLM provider is the core's. When it goes, the gateway's finalize hook removes the provider's gateway config
// and artifact (its deployments, status rows and API keys cascade) and records a teardown naming the gateways that
// may still hold it; the llm_provider.deleted handler then drops it from them. When it changes, the
// llm_provider.updated handler redeploys it wherever it is placed, so gateways pull the new upstream.

// LLMProviderTeardown is a row of mod_ai_gateway_llm_provider_teardowns.
type LLMProviderTeardown struct {
	ProviderID uuid.UUID `gorm:"column:provider_id;primaryKey"`
	OrgID      string    `gorm:"column:org_id"`
	Gateways   []string  `gorm:"column:gateways;serializer:json"`
	LastError  *string   `gorm:"column:last_error"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

// TableName is the module's table.
func (LLMProviderTeardown) TableName() string { return "mod_ai_gateway_llm_provider_teardowns" }

// RecordLLMProviderTeardown is the provider finalize hook's work, in the core's delete transaction tx: it records
// the gateways to drop the provider from and deletes its gateway config and artifact. A provider the gateway kept
// no config of has nothing to tear down.
func RecordLLMProviderTeardown(ctx context.Context, tx *gorm.DB, orgID, providerID string) error {
	return recordLLMProviderTeardown(ctx, tx, orgID, providerID, false)
}

// RecordImportedLLMProviderTeardown is RecordLLMProviderTeardown for a provider a gateway pushed: it names only
// the gateways the control plane sent the provider to, never one that holds it as its own.
func RecordImportedLLMProviderTeardown(ctx context.Context, tx *gorm.DB, orgID, providerID string) error {
	return recordLLMProviderTeardown(ctx, tx, orgID, providerID, true)
}

func recordLLMProviderTeardown(ctx context.Context, tx *gorm.DB, orgID, providerID string, sentOnly bool) error {
	id, err := uuid.Parse(providerID)
	if err != nil {
		return fmt.Errorf("invalid LLM provider id %q: %w", providerID, err)
	}
	db := tx.WithContext(ctx)
	var artifacts int64
	if err := db.Model(&gwmodels.Artifact{}).Where("id = ? AND org_id = ? AND kind = ?", id, orgID, gwmodels.KindLLMProvider).
		Count(&artifacts).Error; err != nil {
		return fmt.Errorf("read the artifact of LLM provider %s: %w", providerID, err)
	}
	if artifacts == 0 {
		return nil
	}
	deployments := gwrepo.NewDeploymentRepo(db)
	var gateways []string
	if sentOnly {
		gateways, err = deployments.SentGateways(ctx, orgID, id)
	} else {
		gateways, err = deployments.DeleteEventGateways(ctx, orgID, id)
	}
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := db.Create(&LLMProviderTeardown{
		ProviderID: id, OrgID: orgID, Gateways: gateways, CreatedAt: now, UpdatedAt: now,
	}).Error; err != nil {
		return fmt.Errorf("record teardown of LLM provider %s: %w", providerID, err)
	}
	if err := db.Where("id = ? AND org_id = ?", id, orgID).Delete(&gwmodels.Artifact{}).Error; err != nil {
		return fmt.Errorf("delete the artifact of LLM provider %s: %w", providerID, err)
	}
	return nil
}

// TeardownLLMProvider is the llm_provider.deleted handler's work: it sends the deleted provider's delete event to
// the gateways its teardown names, then removes the teardown. It returns an error while that fails, so the event
// is retried.
func (s *LLMProviderDeploymentService) TeardownLLMProvider(ctx context.Context, providerID string) error {
	var td LLMProviderTeardown
	err := s.tx(ctx, func(tx *gorm.DB) error { return tx.Where("provider_id = ?", providerID).Take(&td).Error })
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	ref := gwmodels.ArtifactRef{OUID: td.OrgID, ArtifactUUID: td.ProviderID, Kind: gwmodels.KindLLMProvider}
	err = s.tx(ctx, func(tx *gorm.DB) error {
		events, err := s.core.DeleteEventsOn(ref, td.Gateways)
		if err != nil {
			return err
		}
		if err := events.Publish(ctx, tx); err != nil {
			return err
		}
		// Keys still pending revocation on the provider go with it.
		if err := tx.Delete(&gwmodels.PendingKeyRevocation{}, "provider_id = ?", td.ProviderID).Error; err != nil {
			return err
		}
		return tx.Delete(&LLMProviderTeardown{}, "provider_id = ?", td.ProviderID).Error
	})
	if err != nil {
		msg := err.Error()
		if len(msg) > 2000 {
			msg = msg[:2000]
		}
		_ = s.tx(ctx, func(tx *gorm.DB) error {
			return tx.Model(&LLMProviderTeardown{}).Where("provider_id = ?", td.ProviderID).
				Updates(map[string]any{"last_error": msg, "updated_at": time.Now().UTC()}).Error
		})
		return fmt.Errorf("tear down LLM provider %s: %w", providerID, err)
	}
	return nil
}

// RedeployLLMProvider is the llm_provider.updated handler's work: it redeploys the provider on every gateway it is
// placed on, each as a new deployment, so the gateways pull the provider as it now is. A redeploy whose render fails
// stays owed to the worker; only failing to owe it is returned, so the event is retried.
func (s *LLMProviderDeploymentService) RedeployLLMProvider(ctx context.Context, orgID, providerID string) error {
	id, err := uuid.Parse(providerID)
	if err != nil {
		return fmt.Errorf("invalid LLM provider id %q: %w", providerID, err)
	}
	err = s.core.MarkStale(ctx, gwmodels.KindLLMProvider, orgID, id, nil, "the LLM provider changed")
	var failed *reconcile.RenderFailedError
	if errors.As(err, &failed) {
		return nil
	}
	return err
}
