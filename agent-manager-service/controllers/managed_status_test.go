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

package controllers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

type fakeLookup struct {
	statuses map[string]*models.ManagedStatus
	err      error
}

func (f fakeLookup) Statuses(context.Context, string, []string) (map[string]*models.ManagedStatus, error) {
	return f.statuses, f.err
}

func TestManagedStatuses(t *testing.T) {
	ctx := context.Background()
	held := map[string]*models.ManagedStatus{"id-1": {Manager: "ai-gateway"}}
	failing := fakeLookup{err: errors.New("db down")}

	got, err := managedStatuses(ctx, fakeLookup{statuses: held}, models.ManagedKindLLMProvider, "id-1")
	assert.NoError(t, err)
	assert.Equal(t, held, got)
	got, err = managedStatuses(ctx, nil, models.ManagedKindLLMProvider, "id-1")
	assert.NoError(t, err)
	assert.Empty(t, got, "no lookup reports none")
	_, err = managedStatuses(ctx, failing, models.ManagedKindLLMProvider, "id-1")
	assert.Error(t, err, "a read reports a failed lookup")

	assert.Equal(t, held, writtenStatuses(ctx, fakeLookup{statuses: held}, models.ManagedKindLLMProvider, "id-1"))
	assert.Empty(t, writtenStatuses(ctx, failing, models.ManagedKindLLMProvider, "id-1"),
		"a write that committed reports none rather than failing")
}

type fakeProviders struct{ services.LLMProviderService }

func (fakeProviders) List(context.Context, string, int32, int32) ([]*models.LLMProviderResponse, int32, error) {
	return []*models.LLMProviderResponse{{UUID: "id-1", Handle: "p"}}, 1, nil
}

func (fakeProviders) Get(context.Context, string, string) (*models.LLMProviderResponse, error) {
	return &models.LLMProviderResponse{UUID: "id-1", Handle: "p"}, nil
}

type fakeServers struct{ services.MCPServerService }

func (fakeServers) List(context.Context, string, repositories.MCPServerListFilter, int32, int32) ([]*models.MCPServerResponse, int32, error) {
	return []*models.MCPServerResponse{{UUID: "id-1", Handle: "s"}}, 1, nil
}

func (fakeServers) Get(context.Context, string, string) (*models.MCPServerResponse, error) {
	return &models.MCPServerResponse{UUID: "id-1", Handle: "s"}, nil
}

type fakeTemplates struct {
	services.LLMProviderTemplateService
}

func (fakeTemplates) List(context.Context, string, int32, int32) ([]*models.LLMProviderTemplateResponse, int32, error) {
	return []*models.LLMProviderTemplateResponse{{UUID: "id-1", Handle: "t"}}, 1, nil
}

func (fakeTemplates) Get(context.Context, string, string) (*models.LLMProviderTemplateResponse, error) {
	return &models.LLMProviderTemplateResponse{UUID: "id-1", Handle: "t"}, nil
}

// A read whose managed status cannot be read fails rather than show a managed row as unmanaged.
func TestReadsFailWhenTheManagedStatusCannotBeRead(t *testing.T) {
	failing := fakeLookup{err: errors.New("db down")}
	providers := NewLLMProviderController(fakeProviders{}, failing, nil)
	servers := NewMCPServerController(fakeServers{}, failing, nil)
	templates := NewLLMProviderTemplateController(fakeTemplates{}, failing, nil)
	for name, handler := range map[string]http.HandlerFunc{
		"list providers": providers.ListLLMProviders, "get provider": providers.GetLLMProvider,
		"list servers": servers.ListMCPServers, "get server": servers.GetMCPServer,
		"list templates": templates.ListLLMProviderTemplates, "get template": templates.GetLLMProviderTemplate,
	} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest(http.MethodGet, "/x", nil))
		assert.Equal(t, http.StatusInternalServerError, w.Code, name)
	}
}

func TestManagedDocument(t *testing.T) {
	assert.Nil(t, managedDocument(nil))
	assert.Equal(t, &apiv1.ManagedStatus{
		Manager: "ai-gateway", ManagerDisplayName: "AI Gateway", ManagerActive: true, SourceLabel: "prod-eu",
		EditableFields: []string{"description"},
	}, managedDocument(&models.ManagedStatus{
		Manager: "ai-gateway", ManagerDisplayName: "AI Gateway", ManagerActive: true, SourceLabel: "prod-eu",
		EditableFields: []string{"description"},
	}))
}

func TestWriteManagedError(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{&utils.ManagedFieldLockedError{Manager: "ai-gateway", Fields: []string{"displayName"}}, http.StatusConflict, utils.ErrCodeManagedFieldLocked},
		{&utils.ManagedByModuleError{Manager: "ai-gateway"}, http.StatusConflict, utils.ErrCodeManagedByModule},
		{utils.ErrNotManaged, http.StatusNotFound, ""},
	} {
		w := httptest.NewRecorder()
		assert.True(t, writeManagedError(w, c.err), c.err.Error())
		assert.Equal(t, c.status, w.Code, c.err.Error())
		assert.Contains(t, w.Body.String(), c.code)
	}
	assert.False(t, writeManagedError(httptest.NewRecorder(), errors.New("other")))
}
