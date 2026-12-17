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
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// templateEventOf decodes a template event's envelope: its type and the handle it names.
func templateEventOf(t *testing.T, evt eventhub.Event) (string, string) {
	t.Helper()
	var envelope struct {
		Type    string                            `json:"type"`
		Payload gwmodels.LLMProviderTemplateEvent `json:"payload"`
	}
	require.NoError(t, json.Unmarshal([]byte(evt.EventData), &envelope))
	return envelope.Type, envelope.Payload.TemplateHandle
}

func gatewaysOf(gateways ...*gwmodels.Gateway) *gwrepomocks.GatewayRepositoryMock {
	return &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) { return gateways, nil },
	}
}

func TestTemplateNotifierSendsToEveryGatewayOfTheOrganization(t *testing.T) {
	first, second := &gwmodels.Gateway{UUID: uuid.New()}, &gwmodels.Gateway{UUID: uuid.New()}
	gateways := gatewaysOf(first, second)
	hub := &recordingEventHub{}

	for _, eventType := range []string{
		LLMProviderTemplateCreatedEvent, LLMProviderTemplateUpdatedEvent, LLMProviderTemplateDeletedEvent,
	} {
		hub.published = nil
		require.NoError(t, NewLLMProviderTemplateNotifier(gateways, NewGatewayEventsService(hub)).
			Notify(context.Background(), "ou-1", eventType, "acme-llm"))

		require.Len(t, hub.published, 2)
		for i, gw := range []*gwmodels.Gateway{first, second} {
			evt := hub.published[i]
			assert.Equal(t, gw.UUID.String(), evt.GatewayID)
			assert.Equal(t, eventhub.EventType(eventType), evt.EventType)
			assert.Equal(t, llmProviderTemplateEventActions[eventType], evt.Action)
			assert.Equal(t, "llmprovidertemplate:acme-llm", evt.EntityID,
				"a template's events never share an entity with a provider's or proxy's")
			gotType, gotHandle := templateEventOf(t, evt)
			assert.Equal(t, eventType, gotType)
			assert.Equal(t, "acme-llm", gotHandle)
		}
	}
	for _, call := range gateways.GetByOrganizationIDCalls() {
		assert.Equal(t, "ou-1", call.OuID)
	}
}

// One gateway's failure doesn't keep the event from the rest, and is returned so the delivery is retried.
func TestTemplateNotifierReportsTheGatewaysItMissed(t *testing.T) {
	down, up := &gwmodels.Gateway{UUID: uuid.New()}, &gwmodels.Gateway{UUID: uuid.New()}
	hub := &recordingEventHub{fail: func(evt eventhub.Event) error {
		if evt.GatewayID == down.UUID.String() {
			return errors.New("unreachable")
		}
		return nil
	}}

	err := NewLLMProviderTemplateNotifier(gatewaysOf(down, up), NewGatewayEventsService(hub)).
		Notify(context.Background(), "ou-1", LLMProviderTemplateUpdatedEvent, "acme-llm")

	require.Error(t, err)
	assert.Contains(t, err.Error(), down.UUID.String())
	require.Len(t, hub.published, 1)
	assert.Equal(t, up.UUID.String(), hub.published[0].GatewayID)

	unlisted := &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
			return nil, errors.New("db down")
		},
	}
	assert.Error(t, NewLLMProviderTemplateNotifier(unlisted, NewGatewayEventsService(&recordingEventHub{})).
		Notify(context.Background(), "ou-1", LLMProviderTemplateUpdatedEvent, "acme-llm"))
}

// templateCore is a core with one organization template, acme-llm, beside the built-in openai.
func templateCore() *gwtest.Core {
	return &gwtest.Core{GetLLMProviderTemplateFunc: func(_ context.Context, _, handle string) (modkit.LLMProviderTemplate, error) {
		switch handle {
		case "acme-llm":
			return modkit.LLMProviderTemplate{Handle: "acme-llm", DisplayName: "Acme Inference"}, nil
		case "openai":
			return modkit.LLMProviderTemplate{Handle: "openai", DisplayName: "OpenAI", BuiltIn: true}, nil
		}
		return modkit.LLMProviderTemplate{}, modkit.ErrNotFound
	}}
}

var acmeTokens = gwmodels.TokenExtraction{
	PromptTokens:     &gwmodels.ExtractionIdentifier{Location: "payload", Identifier: "$.meta.tokens.in"},
	CompletionTokens: &gwmodels.ExtractionIdentifier{Location: "payload", Identifier: "$.meta.tokens.out"},
	ResponseModel:    &gwmodels.ExtractionIdentifier{Location: "header", Identifier: "x-model"},
	// No identifier: nothing for the gateway to extract with, so it is not rendered.
	TotalTokens: &gwmodels.ExtractionIdentifier{Location: "payload"},
}

func TestTemplateGatewaySettingsChangeTellsTheGateways(t *testing.T) {
	gw := &gwmodels.Gateway{UUID: uuid.New()}
	hub := &recordingEventHub{}
	repo := &gwrepomocks.LLMProviderTemplateConfigRepositoryMock{
		PutFunc: func(string, string, gwmodels.TokenExtraction) error { return nil },
	}
	svc := NewLLMProviderTemplateConfigService(repo, templateCore()).
		WithNotifier(NewLLMProviderTemplateNotifier(gatewaysOf(gw), NewGatewayEventsService(hub)))

	_, err := svc.Put(context.Background(), "ou-1", "acme-llm", acmeTokens)

	require.NoError(t, err)
	require.Len(t, repo.PutCalls(), 1)
	require.Len(t, hub.published, 1)
	eventType, handle := templateEventOf(t, hub.published[0])
	assert.Equal(t, LLMProviderTemplateUpdatedEvent, eventType)
	assert.Equal(t, "acme-llm", handle)

	// A built-in is refused before anything is saved or sent.
	_, err = svc.Put(context.Background(), "ou-1", "openai", acmeTokens)
	require.ErrorIs(t, err, gwerr.ErrSystemTemplateImmutable)
	assert.Len(t, repo.PutCalls(), 1)
	assert.Len(t, hub.published, 1)
}

// The settings are saved even when no gateway can be told: the gateways get the template another way.
func TestTemplateGatewaySettingsAreSavedWhenTheGatewaysCannotBeTold(t *testing.T) {
	repo := &gwrepomocks.LLMProviderTemplateConfigRepositoryMock{
		PutFunc: func(string, string, gwmodels.TokenExtraction) error { return nil },
	}
	unlisted := &gwrepomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*gwmodels.Gateway, error) {
			return nil, errors.New("db down")
		},
	}
	svc := NewLLMProviderTemplateConfigService(repo, templateCore()).
		WithNotifier(NewLLMProviderTemplateNotifier(unlisted, NewGatewayEventsService(&recordingEventHub{})))

	got, err := svc.Put(context.Background(), "ou-1", "acme-llm", acmeTokens)

	require.NoError(t, err)
	assert.Equal(t, acmeTokens, got)
	assert.Len(t, repo.PutCalls(), 1)
}

func TestTemplateManifestRendersTheCoreTemplateWithItsTokenSettings(t *testing.T) {
	repo := &gwrepomocks.LLMProviderTemplateConfigRepositoryMock{
		GetFunc: func(string, string) (gwmodels.TokenExtraction, error) { return acmeTokens, nil },
	}
	manifest, err := NewLLMProviderTemplateConfigService(repo, templateCore()).Manifest(context.Background(), "ou-1", "acme-llm")
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(manifest), &got))
	assert.Equal(t, map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1",
		"kind":       "LlmProviderTemplate",
		"metadata":   map[string]any{"name": "acme-llm"},
		"spec": map[string]any{
			"displayName":      "Acme Inference",
			"promptTokens":     map[string]any{"location": "payload", "identifier": "$.meta.tokens.in"},
			"completionTokens": map[string]any{"location": "payload", "identifier": "$.meta.tokens.out"},
			"responseModel":    map[string]any{"location": "header", "identifier": "x-model"},
		},
	}, got)

	zipped, err := gwutil.CreateLLMProviderTemplateYamlZip(map[string]string{"acme-llm": manifest})
	require.NoError(t, err)
	r, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	require.NoError(t, err)
	require.Len(t, r.File, 1)
	assert.Equal(t, "llm-provider-template-acme-llm.yaml", r.File[0].Name, "the entry name the gateway looks for")
}

// The gateway ships the built-in templates, and an unknown handle has nothing to serve: both are not found, and a
// failed read of the settings is not.
func TestTemplateManifestServesOnlyTheOrganizationsOwnTemplates(t *testing.T) {
	repo := &gwrepomocks.LLMProviderTemplateConfigRepositoryMock{
		GetFunc: func(string, string) (gwmodels.TokenExtraction, error) {
			return gwmodels.TokenExtraction{}, errors.New("db down")
		},
	}
	svc := NewLLMProviderTemplateConfigService(repo, templateCore())

	for _, handle := range []string{"openai", "missing"} {
		_, err := svc.Manifest(context.Background(), "ou-1", handle)
		assert.ErrorIs(t, err, gwerr.ErrLLMProviderTemplateNotFound, handle)
	}
	_, err := svc.Manifest(context.Background(), "ou-1", "acme-llm")
	require.Error(t, err)
	assert.NotErrorIs(t, err, gwerr.ErrLLMProviderTemplateNotFound)
}

// providerOn is a renderable provider whose template is handle.
func providerOn(handle string) *gwmodels.LLMProvider {
	p := renderableProvider()
	p.TemplateHandle, p.Configuration.Template = handle, handle
	return p
}

// kindWithTemplates is the provider kind over provider, with the templates of templateCore.
func kindWithTemplates(provider *gwmodels.LLMProvider) *LLMProviderKind {
	kind := NewLLMProviderKind(nil, templateCore())
	kind.load = func(context.Context, gwmodels.ArtifactRef) (*gwmodels.LLMProvider, error) { return provider, nil }
	return kind
}

func TestProviderOnAnOwnTemplateSendsTheTemplateFirst(t *testing.T) {
	events, err := kindWithTemplates(providerOn("acme-llm")).PrerequisiteEvents(context.Background(), reconcile.EventRef{
		Placement: gwmodels.Placement{ArtifactRef: gwmodels.ArtifactRef{OUID: "ou-1"}},
	})

	require.NoError(t, err)
	require.Len(t, events, 1)
	require.NoError(t, events[0].Err())
	assert.Equal(t, eventhub.EventType(LLMProviderTemplateUpdatedEvent), events[0].EventType)
	assert.Equal(t, "llmprovidertemplate:acme-llm", events[0].EntityID)
	_, handle := templateEventOf(t, events[0])
	assert.Equal(t, "acme-llm", handle)
}

// The gateway ships the built-in templates; a provider naming no template or an unknown one has nothing to send.
func TestProviderOnABuiltInTemplateSendsNothingFirst(t *testing.T) {
	for _, handle := range []string{"openai", "", "missing"} {
		events, err := kindWithTemplates(providerOn(handle)).PrerequisiteEvents(context.Background(), reconcile.EventRef{})
		require.NoError(t, err, handle)
		assert.Empty(t, events, handle)
	}
}

// A failed lookup fails the deploy rather than send a provider whose template the gateway may not have.
func TestATemplateLookupFailureFailsTheDeploy(t *testing.T) {
	kind := NewLLMProviderKind(nil, &gwtest.Core{
		GetLLMProviderTemplateFunc: func(context.Context, string, string) (modkit.LLMProviderTemplate, error) {
			return modkit.LLMProviderTemplate{}, errors.New("db down")
		},
	})
	kind.load = func(context.Context, gwmodels.ArtifactRef) (*gwmodels.LLMProvider, error) {
		return providerOn("acme-llm"), nil
	}
	_, err := kind.PrerequisiteEvents(context.Background(), reconcile.EventRef{})
	require.Error(t, err)

	kind.load = func(context.Context, gwmodels.ArtifactRef) (*gwmodels.LLMProvider, error) {
		return nil, errors.New("gone")
	}
	_, err = kind.PrerequisiteEvents(context.Background(), reconcile.EventRef{})
	assert.Error(t, err)
}

// The template event goes to the same gateway, in the same transaction, just before the deploy event, on a deploy
// and on a restore.
func TestDeployAndRestoreSendTheTemplateBeforeTheProvider(t *testing.T) {
	provider := providerOn("acme-llm")
	f := newStatusPathFixture(t, provider.UUID)
	svc := NewLLMProviderDeploymentService(sentinelTx, f.repo, &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc:   func(context.Context, string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
		GetByHandleFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
	}, f.gatewayRepo(), NewGatewayEventsService(f.hub), f.core(kindWithTemplates(provider)))

	_, err := svc.DeployLLMProvider(context.Background(), "provider-handle",
		&gwmodels.DeployAPIRequest{GatewayID: f.gateway.UUID.String()}, "ou-1")
	require.NoError(t, err)
	f.row.Status = gwmodels.DeploymentStatusFailed
	_, err = svc.RestoreLLMProviderDeployment(context.Background(), "provider-handle",
		f.deployment.DeploymentID.String(), f.gateway.UUID.String(), "ou-1")
	require.NoError(t, err)

	require.Len(t, f.hub.published, 4)
	for i, want := range []string{
		LLMProviderTemplateUpdatedEvent, "llmprovider.deployed", LLMProviderTemplateUpdatedEvent, "llmprovider.deployed",
	} {
		evt := f.hub.published[i]
		assert.Equal(t, eventhub.EventType(want), evt.EventType, i)
		assert.Equal(t, f.gateway.UUID.String(), evt.GatewayID, i)
		assert.Same(t, txSentinel, f.hub.txs[i], "event %d is written in the deploy's transaction", i)
	}
}
