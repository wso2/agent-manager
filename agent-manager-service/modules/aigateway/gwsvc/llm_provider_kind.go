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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// renderedDeployment names a rendered artifact after its handle and its content, so two renders of the same
// configuration share a name and a changed one gets a new one.
func renderedDeployment(handle string, content []byte) reconcile.Rendered {
	sum := sha256.Sum256(content)
	return reconcile.Rendered{Name: handle + "-" + hex.EncodeToString(sum[:4]), Content: content}
}

// LLMProviderKind deploys LLM providers. Gateways store a provider under its UUID.
type LLMProviderKind struct {
	db   *gorm.DB
	load func(ctx context.Context, artifact gwmodels.ArtifactRef) (*gwmodels.LLMProvider, error)
	// isCustomTemplate says whether handle is one of the organization's own templates, which the gateway does not
	// ship: false for a built-in or unknown handle.
	isCustomTemplate func(ctx context.Context, ouID, handle string) (bool, error)
}

// NewLLMProviderKind reads providers from the core and their gateway configs through the request's transaction
// when there is one.
func NewLLMProviderKind(db *gorm.DB, core modkit.CoreAPI) *LLMProviderKind {
	return &LLMProviderKind{
		db: db,
		load: func(ctx context.Context, artifact gwmodels.ArtifactRef) (*gwmodels.LLMProvider, error) {
			return gwrepo.NewLLMProviderRepo(gwtx.Or(ctx, db), core).GetByUUID(ctx, artifact.ArtifactUUID.String(), artifact.OUID)
		},
		isCustomTemplate: func(ctx context.Context, ouID, handle string) (bool, error) {
			t, err := core.GetLLMProviderTemplate(ctx, ouID, handle)
			if errors.Is(err, modkit.ErrNotFound) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			return !t.BuiltIn, nil
		},
	}
}

func (k *LLMProviderKind) Name() string        { return gwmodels.KindLLMProvider }
func (k *LLMProviderKind) RendersInline() bool { return true }

func (k *LLMProviderKind) GatewayArtifactID(artifact gwmodels.ArtifactRef) string {
	return artifact.ArtifactUUID.String()
}

func (k *LLMProviderKind) Render(ctx context.Context, artifact gwmodels.ArtifactRef) (reconcile.Rendered, error) {
	provider, err := k.load(ctx, artifact)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("LLM provider %s not found", artifact.ArtifactUUID))
	}
	if err != nil {
		return reconcile.Rendered{}, fmt.Errorf("failed to get provider: %w", err)
	}
	if !provider.HasGatewayConfig() {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("LLM provider %s has no gateway config", artifact.ArtifactUUID))
	}
	content, err := renderLLMProvider(provider)
	if err != nil {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("%w: invalid LLM provider configuration: %w", httpx.ErrInvalidInput, err))
	}
	return renderedDeployment(provider.Configuration.Handle, []byte(content)), nil
}

func (k *LLMProviderKind) DeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := providerDeploymentEvent(ref.Placement, ref.DeploymentID, ref.PerformedAt)
	return eventhub.NewGatewayEvent("llmprovider.deployed", "CREATE", payload.ProviderID, payload)
}

func (k *LLMProviderKind) UndeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &gwmodels.LLMProviderUndeploymentEvent{
		ProviderID:     ref.ArtifactUUID.String(),
		PerformedAt:    ref.PerformedAt,
		GatewayID:      ref.GatewayUUID.String(),
		OrganizationID: ref.OUID,
	}
	return eventhub.NewGatewayEvent("llmprovider.undeployed", "DELETE", payload.ProviderID, payload)
}

// PrerequisiteEvents sends the gateway the provider's own template before the provider: an
// llmprovidertemplate.updated event, on which the gateway fetches the template, so a gateway that never had it (one
// registered after the template was made, or one that missed the template's events) can deploy the provider. The
// template is the provider's current one, as a gateway pulling the deployment gets it. A built-in template sends
// nothing: the gateway ships it.
func (k *LLMProviderKind) PrerequisiteEvents(ctx context.Context, ref reconcile.EventRef) ([]eventhub.Event, error) {
	provider, err := k.load(gwtx.With(ctx, ref.Tx), ref.ArtifactRef)
	if err != nil {
		return nil, fmt.Errorf("failed to read LLM provider %s for its template: %w", ref.ArtifactUUID, err)
	}
	handle := strings.TrimSpace(provider.TemplateHandle)
	if handle == "" {
		return nil, nil
	}
	custom, err := k.isCustomTemplate(ctx, ref.OUID, handle)
	if err != nil {
		return nil, fmt.Errorf("failed to look up LLM provider template %s: %w", handle, err)
	}
	if !custom {
		return nil, nil
	}
	return []eventhub.Event{NewLLMProviderTemplateEvent(LLMProviderTemplateUpdatedEvent, handle)}, nil
}

// DeleteEvent drops the provider's config from the gateway: an undeploy keeps it, its keys and its policies.
func (k *LLMProviderKind) DeleteEvent(artifact gwmodels.ArtifactRef) eventhub.Event {
	payload := &gwmodels.LLMProviderDeletionEvent{ProviderID: artifact.ArtifactUUID.String()}
	return eventhub.NewGatewayEvent("llmprovider.deleted", "DELETE", payload.ProviderID, payload)
}
