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
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/resources"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// templateEventOf decodes a template event's envelope: its type and the handle it names.
func templateEventOf(t *testing.T, evt eventhub.Event) (string, string) {
	t.Helper()
	var envelope struct {
		Type    string                          `json:"type"`
		Payload models.LLMProviderTemplateEvent `json:"payload"`
	}
	require.NoError(t, json.Unmarshal([]byte(evt.EventData), &envelope))
	return envelope.Type, envelope.Payload.TemplateHandle
}

// templateServiceWithGateways is a template service whose organization has gateways, sending to hub.
func templateServiceWithGateways(
	repo *repomocks.LLMProviderTemplateRepositoryMock, gatewayRepo *repomocks.GatewayRepositoryMock, hub *recordingEventHub,
) *LLMProviderTemplateService {
	store := NewLLMTemplateStore()
	store.Load(resources.BuiltInLLMProviderTemplates)
	return NewLLMProviderTemplateService(repo, store, gatewayRepo, NewGatewayEventsService(hub))
}

func orgGateways(gateways ...*models.Gateway) *repomocks.GatewayRepositoryMock {
	return &repomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*models.Gateway, error) { return gateways, nil },
	}
}

func TestCustomTemplateChangesAreSentToEveryGatewayOfTheOrganization(t *testing.T) {
	cases := []struct {
		name      string
		eventType string
		change    func(*LLMProviderTemplateService) error
	}{
		{"create", LLMProviderTemplateCreatedEvent, func(s *LLMProviderTemplateService) error {
			_, err := s.Create(templateManifestOUID, "user", &models.LLMProviderTemplate{Handle: "acme-llm", Name: "Acme"})
			return err
		}},
		{"update", LLMProviderTemplateUpdatedEvent, func(s *LLMProviderTemplateService) error {
			_, err := s.Update(templateManifestOUID, "acme-llm", &models.LLMProviderTemplate{Name: "Acme"})
			return err
		}},
		{"delete", LLMProviderTemplateDeletedEvent, func(s *LLMProviderTemplateService) error {
			return s.Delete(templateManifestOUID, "acme-llm")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &repomocks.LLMProviderTemplateRepositoryMock{
				ExistsFunc:      func(string, string) (bool, error) { return false, nil },
				CreateFunc:      func(*models.LLMProviderTemplate) error { return nil },
				UpdateFunc:      func(*models.LLMProviderTemplate) error { return nil },
				DeleteFunc:      func(string, string) error { return nil },
				GetByHandleFunc: func(string, string) (*models.LLMProviderTemplate, error) { return acmeTemplateRow(), nil },
			}
			first, second := &models.Gateway{UUID: uuid.New()}, &models.Gateway{UUID: uuid.New()}
			gatewayRepo := orgGateways(first, second)
			hub := &recordingEventHub{}

			require.NoError(t, tc.change(templateServiceWithGateways(repo, gatewayRepo, hub)))

			require.Len(t, gatewayRepo.GetByOrganizationIDCalls(), 1)
			assert.Equal(t, templateManifestOUID, gatewayRepo.GetByOrganizationIDCalls()[0].OuID)
			require.Len(t, hub.published, 2)
			for i, gw := range []*models.Gateway{first, second} {
				evt := hub.published[i]
				assert.Equal(t, gw.UUID.String(), evt.GatewayID)
				assert.Equal(t, eventhub.EventType(tc.eventType), evt.EventType)
				assert.Equal(t, "llmprovidertemplate:acme-llm", evt.EntityID,
					"a template's events never share an entity with a provider's or proxy's")
				gotType, gotHandle := templateEventOf(t, evt)
				assert.Equal(t, tc.eventType, gotType)
				assert.Equal(t, "acme-llm", gotHandle)
			}
		})
	}
}

// A change that isn't saved tells no gateway: the organization's gateways are not even listed.
func TestAFailedTemplateChangeSendsNoEvent(t *testing.T) {
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		UpdateFunc: func(*models.LLMProviderTemplate) error { return gorm.ErrRecordNotFound },
		DeleteFunc: func(string, string) error { return errors.New("db down") },
	}
	hub := &recordingEventHub{}
	svc := templateServiceWithGateways(repo, &repomocks.GatewayRepositoryMock{}, hub)

	_, err := svc.Update(templateManifestOUID, "acme-llm", &models.LLMProviderTemplate{Name: "Acme"})
	assert.ErrorIs(t, err, utils.ErrLLMProviderTemplateNotFound)
	err = svc.Delete(templateManifestOUID, "acme-llm")
	require.Error(t, err)
	assert.NotErrorIs(t, err, utils.ErrLLMProviderTemplateNotFound)
	assert.Empty(t, hub.published)
}

// The template change is saved before any gateway is told: a gateway that can't be reached, or an organization
// whose gateways can't be listed, doesn't fail it, and one gateway's failure doesn't keep the event from the rest.
func TestTemplateEventFailuresDoNotFailTheChange(t *testing.T) {
	repo := &repomocks.LLMProviderTemplateRepositoryMock{DeleteFunc: func(string, string) error { return nil }}

	unlisted := &repomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*models.Gateway, error) {
			return nil, errors.New("db down")
		},
	}
	require.NoError(t, templateServiceWithGateways(repo, unlisted, &recordingEventHub{}).Delete(templateManifestOUID, "acme-llm"))

	down, up := &models.Gateway{UUID: uuid.New()}, &models.Gateway{UUID: uuid.New()}
	hub := &recordingEventHub{fail: func(evt eventhub.Event) error {
		if evt.GatewayID == down.UUID.String() {
			return errors.New("unreachable")
		}
		return nil
	}}
	require.NoError(t, templateServiceWithGateways(repo, orgGateways(down, up), hub).Delete(templateManifestOUID, "acme-llm"))
	require.Len(t, hub.published, 1)
	assert.Equal(t, up.UUID.String(), hub.published[0].GatewayID)
}

// providerContent is a rendered provider naming template.
func providerContent(t *testing.T, template string) []byte {
	t.Helper()
	provider := renderableProvider()
	provider.TemplateHandle = template
	content, err := renderLLMProvider(provider)
	require.NoError(t, err)
	return []byte(content)
}

// kindWithCustomTemplates is a provider kind for which only the handles in custom are the organization's custom
// templates; it records the lookups.
func kindWithCustomTemplates(provider *models.LLMProvider, lookups *[]string, custom ...string) *LLMProviderKind {
	kind := providerKindOf(provider)
	kind.isCustomTemplate = func(tx *gorm.DB, handle, ouID string) (bool, error) {
		*lookups = append(*lookups, handle+"@"+ouID)
		for _, c := range custom {
			if c == handle {
				return true, nil
			}
		}
		return false, nil
	}
	return kind
}

func TestProviderOnACustomTemplateSendsTheTemplateFirst(t *testing.T) {
	var lookups []string
	kind := kindWithCustomTemplates(renderableProvider(), &lookups, "acme-llm")

	events, err := kind.PrerequisiteEvents(reconcile.EventRef{
		Placement: models.Placement{ArtifactRef: models.ArtifactRef{OUID: "ou-1"}},
		Content:   providerContent(t, "acme-llm"),
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"acme-llm@ou-1"}, lookups, "the template is looked up in the provider's organization")
	require.Len(t, events, 1)
	require.NoError(t, events[0].Err())
	assert.Equal(t, eventhub.EventType(LLMProviderTemplateUpdatedEvent), events[0].EventType)
	assert.Equal(t, "llmprovidertemplate:acme-llm", events[0].EntityID)
	_, handle := templateEventOf(t, events[0])
	assert.Equal(t, "acme-llm", handle)
}

// The gateway ships the built-in templates, and content naming no template has nothing to send.
func TestProviderOnABuiltInTemplateSendsNothingFirst(t *testing.T) {
	var lookups []string
	kind := kindWithCustomTemplates(renderableProvider(), &lookups, "acme-llm")
	ref := reconcile.EventRef{Content: providerContent(t, "openai")}

	events, err := kind.PrerequisiteEvents(ref)
	require.NoError(t, err)
	assert.Empty(t, events)

	ref.Content = []byte("kind: test\n")
	events, err = kind.PrerequisiteEvents(ref)
	require.NoError(t, err)
	assert.Empty(t, events)
	assert.Equal(t, []string{"openai@"}, lookups, "content naming no template is not looked up")
}

// A failed lookup fails the deploy rather than send a provider whose template the gateway may not have.
func TestATemplateLookupFailureFailsTheDeploy(t *testing.T) {
	kind := providerKindOf(renderableProvider())
	kind.isCustomTemplate = func(*gorm.DB, string, string) (bool, error) { return false, errors.New("db down") }

	_, err := kind.PrerequisiteEvents(reconcile.EventRef{Content: providerContent(t, "acme-llm")})
	assert.Error(t, err)
}

// The template event goes to the same gateway, in the same transaction, just before the deploy event.
func TestDeployOfAProviderOnACustomTemplateSendsTheTemplateBeforeTheProvider(t *testing.T) {
	provider := renderableProvider()
	provider.TemplateHandle = "acme-llm"
	f := newStatusPathFixture(t, provider.UUID)
	var lookups []string
	svc := NewLLMProviderDeploymentService(sentinelTx, f.repo, &repomocks.LLMProviderRepositoryMock{
		GetByHandleFunc: func(string, string) (*models.LLMProvider, error) { return provider, nil },
	}, nil, f.gatewayRepo(), NewGatewayEventsService(f.hub),
		f.core(kindWithCustomTemplates(provider, &lookups, "acme-llm")))

	_, err := svc.DeployLLMProvider("provider-handle", &models.DeployAPIRequest{GatewayID: f.gateway.UUID.String()}, "ou-1")

	require.NoError(t, err)
	require.Len(t, f.hub.published, 2)
	assert.Equal(t, eventhub.EventType(LLMProviderTemplateUpdatedEvent), f.hub.published[0].EventType)
	assert.Equal(t, eventhub.EventType("llmprovider.deployed"), f.hub.published[1].EventType)
	for i, evt := range f.hub.published {
		assert.Equal(t, f.gateway.UUID.String(), evt.GatewayID)
		assert.Same(t, txSentinel, f.hub.txs[i], "both events are written in the deploy's transaction")
	}
}

// A restore sends the template the restored version names, not the provider's current one.
func TestRestoreSendsTheTemplateOfTheRestoredVersion(t *testing.T) {
	provider := renderableProvider()
	provider.TemplateHandle = "openai"
	f := newStatusPathFixture(t, provider.UUID)
	f.deployment.Content = providerContent(t, "acme-llm")
	f.row.Status = models.DeploymentStatusFailed
	var lookups []string
	svc := NewLLMProviderDeploymentService(sentinelTx, f.repo, &repomocks.LLMProviderRepositoryMock{
		GetByHandleFunc: func(string, string) (*models.LLMProvider, error) { return provider, nil },
	}, nil, f.gatewayRepo(), NewGatewayEventsService(f.hub),
		f.core(kindWithCustomTemplates(provider, &lookups, "acme-llm")))

	_, err := svc.RestoreLLMProviderDeployment("provider-handle", f.deployment.DeploymentID.String(),
		f.gateway.UUID.String(), "ou-1")

	require.NoError(t, err)
	require.Len(t, f.hub.published, 2)
	_, handle := templateEventOf(t, f.hub.published[0])
	assert.Equal(t, "acme-llm", handle)
	assert.Equal(t, eventhub.EventType("llmprovider.deployed"), f.hub.published[1].EventType)
}
