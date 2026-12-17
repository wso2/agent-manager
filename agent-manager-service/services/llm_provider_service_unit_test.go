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

package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// providerService is the provider service on repo, with the built-in templates and no organization templates.
func providerService(repo *repomocks.LLMProviderRepositoryMock) LLMProviderService {
	templates := NewLLMProviderTemplateService(&repomocks.LLMProviderTemplateRepositoryMock{
		GetFunc: func(context.Context, string, string) (*models.LLMProviderTemplateResponse, error) {
			return nil, utils.ErrLLMProviderTemplateNotFound
		},
	})
	return NewLLMProviderService(repo, templates)
}

// storing records what the repository is asked to create.
func storing(got *repositories.LLMProviderInput) *repomocks.LLMProviderRepositoryMock {
	return &repomocks.LLMProviderRepositoryMock{
		CreateFunc: func(_ context.Context, _ string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			*got = in
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
	}
}

func ptr(s string) *string { return &s }

// A provider takes what its template supplies and the caller left out: the main URL, the auth scheme and the
// prefix of a new credential.
func TestLLMProviderCreateFillsTheTemplateDefaults(t *testing.T) {
	var got repositories.LLMProviderInput
	_, err := providerService(storing(&got)).Create(context.Background(), "ou", repositories.LLMProviderInput{
		Handle: "openai-main", DisplayName: "OpenAI", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{
			Auth: &models.LLMProviderEndpointAuth{Value: ptr("sk-1")},
		}},
	})
	require.NoError(t, err)
	main := got.Upstream.Main
	require.NotNil(t, main)
	assert.Equal(t, "https://api.openai.com/v1", main.URL)
	assert.Equal(t, "api-key", main.Auth.Type)
	assert.Equal(t, "Authorization", main.Auth.Header)
	assert.Equal(t, "Bearer sk-1", *main.Auth.Value)
}

// What the caller sets wins over the template, and a kept credential (no value) gets no prefix.
func TestLLMProviderCreateKeepsWhatTheCallerSet(t *testing.T) {
	var got repositories.LLMProviderInput
	_, err := providerService(storing(&got)).Create(context.Background(), "ou", repositories.LLMProviderInput{
		Handle: "openai-own", DisplayName: "OpenAI", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{
			URL: "https://proxy.internal/v1", Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "x-key"},
		}},
	})
	require.NoError(t, err)
	assert.Equal(t, "https://proxy.internal/v1", got.Upstream.Main.URL)
	assert.Equal(t, "x-key", got.Upstream.Main.Auth.Header)
	assert.Nil(t, got.Upstream.Main.Auth.Value)
}

// A provider is refused before it is stored when its handle, template, upstream or auth type is wrong.
func TestLLMProviderCreateRefusals(t *testing.T) {
	endpoint := &models.LLMProviderEndpoint{URL: "https://llm.example.com"}
	for name, in := range map[string]repositories.LLMProviderInput{
		"bad handle":       {Handle: "bad handle", DisplayName: "x", Template: "openai"},
		"no template":      {Handle: "p", DisplayName: "x", Upstream: models.LLMProviderUpstream{Main: endpoint}},
		"unknown template": {Handle: "p", DisplayName: "x", Template: "missing", Upstream: models.LLMProviderUpstream{Main: endpoint}},
		"bad auth type": {Handle: "p", DisplayName: "x", Template: "openai", Upstream: models.LLMProviderUpstream{
			Sandbox: &models.LLMProviderEndpoint{URL: "https://s", Auth: &models.LLMProviderEndpointAuth{Type: "basic"}},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := providerService(&repomocks.LLMProviderRepositoryMock{}).Create(context.Background(), "ou", in)
			require.Error(t, err)
			assert.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)
		})
	}
}

// An update gets no auth block from the template: an endpoint sent without one loses its credential.
func TestLLMProviderUpdateAddsNoAuthBlock(t *testing.T) {
	var got repositories.LLMProviderInput
	repo := &repomocks.LLMProviderRepositoryMock{
		UpdateFunc: func(_ context.Context, _ string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			got = in
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
	}
	_, err := providerService(repo).Update(context.Background(), "ou", repositories.LLMProviderInput{
		Handle: "openai-main", DisplayName: "OpenAI", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{}},
	})
	require.NoError(t, err)
	assert.Equal(t, "https://api.openai.com/v1", got.Upstream.Main.URL, "the URL still comes from the template")
	assert.Nil(t, got.Upstream.Main.Auth)
}

// An empty api-key value is refused on either endpoint, on create and update: removing a credential is dropping
// the auth block (or type none), never an empty value.
func TestLLMProviderEmptyAPIKeyValueIsRefused(t *testing.T) {
	emptyKey := func(v string) *models.LLMProviderEndpoint {
		return &models.LLMProviderEndpoint{URL: "https://llm.example.com", Auth: &models.LLMProviderEndpointAuth{
			Type: "api-key", Header: "Authorization", Value: ptr(v),
		}}
	}
	ok := &models.LLMProviderEndpoint{URL: "https://llm.example.com"}
	repo := &repomocks.LLMProviderRepositoryMock{}
	for name, up := range map[string]models.LLMProviderUpstream{
		"main empty":         {Main: emptyKey("")},
		"main blank":         {Main: emptyKey("  ")},
		"sandbox empty":      {Main: ok, Sandbox: emptyKey("")},
		"template auth type": {Main: &models.LLMProviderEndpoint{Auth: &models.LLMProviderEndpointAuth{Value: ptr("")}}},
	} {
		in := repositories.LLMProviderInput{Handle: "p", DisplayName: "x", Template: "openai", Upstream: up}
		t.Run(name+" create", func(t *testing.T) {
			_, err := providerService(repo).Create(context.Background(), "ou", in)
			require.Error(t, err)
			v := httpx.IsValidationError(err)
			require.NotNil(t, v, "a 400, got %v", err)
			assert.Contains(t, v.Reason, "auth.value is empty")
		})
		t.Run(name+" update", func(t *testing.T) {
			_, err := providerService(repo).Update(context.Background(), "ou", in)
			require.Error(t, err)
			assert.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)
		})
	}
	assert.Empty(t, repo.CreateCalls())
	assert.Empty(t, repo.UpdateCalls())
}

// providerServiceWithTemplate is the provider service on repo, where the organization template "own" is t.
func providerServiceWithTemplate(repo *repomocks.LLMProviderRepositoryMock, t *models.LLMProviderTemplateResponse) LLMProviderService {
	templates := NewLLMProviderTemplateService(&repomocks.LLMProviderTemplateRepositoryMock{
		GetFunc: func(context.Context, string, string) (*models.LLMProviderTemplateResponse, error) {
			return t, nil
		},
	})
	return NewLLMProviderService(repo, templates)
}

// A description over the limit, and an upstream that neither the caller nor the template gives a URL, are refused.
func TestLLMProviderCreateRefusesALongDescriptionAndNoUpstream(t *testing.T) {
	repo := &repomocks.LLMProviderRepositoryMock{}
	_, err := providerService(repo).Create(context.Background(), "ou", repositories.LLMProviderInput{
		Handle: "p", DisplayName: "x", Template: "openai", Description: strings.Repeat("d", maxProviderDescription+1),
	})
	require.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)

	for name, tmpl := range map[string]*models.LLMProviderTemplateResponse{
		"template without metadata":    {Handle: "own"},
		"template with empty metadata": {Handle: "own", Metadata: &models.LLMProviderTemplateMetadata{}},
		"template with only auth": {Handle: "own", Metadata: &models.LLMProviderTemplateMetadata{
			Auth: &models.LLMProviderTemplateAuth{Type: "api-key", Header: "x-key"},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := providerServiceWithTemplate(repo, tmpl).Create(context.Background(), "ou",
				repositories.LLMProviderInput{Handle: "p", DisplayName: "x", Template: "own"})
			v := httpx.IsValidationError(err)
			require.NotNil(t, v, "a 400, got %v", err)
			assert.Equal(t, "Missing upstream", v.Message)
		})
	}
	assert.Empty(t, repo.CreateCalls())
}

// A template lookup that fails for a reason other than a missing template is not reported as an unknown template.
func TestLLMProviderCreateReportsATemplateLookupFailure(t *testing.T) {
	templates := NewLLMProviderTemplateService(&repomocks.LLMProviderTemplateRepositoryMock{
		GetFunc: func(context.Context, string, string) (*models.LLMProviderTemplateResponse, error) {
			return nil, assert.AnError
		},
	})
	_, err := NewLLMProviderService(&repomocks.LLMProviderRepositoryMock{}, templates).Create(context.Background(), "ou",
		repositories.LLMProviderInput{Handle: "p", DisplayName: "x", Template: "own"})
	assert.ErrorIs(t, err, assert.AnError)
	assert.Nil(t, httpx.IsValidationError(err))
}

// An endpoint kept by reference keeps it: the template's URL fills only an endpoint with neither.
func TestLLMProviderCreateKeepsAnEndpointRef(t *testing.T) {
	var got repositories.LLMProviderInput
	_, err := providerService(storing(&got)).Create(context.Background(), "ou", repositories.LLMProviderInput{
		Handle: "p", DisplayName: "x", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{Ref: "shared"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "shared", got.Upstream.Main.Ref)
	assert.Empty(t, got.Upstream.Main.URL)
}

// Reads and deletes refuse a bad handle before the repository, and a failed list is reported.
func TestLLMProviderReadsAndDeletes(t *testing.T) {
	repo := &repomocks.LLMProviderRepositoryMock{
		ListFunc: func(context.Context, string) ([]*models.LLMProviderResponse, error) { return nil, assert.AnError },
	}
	svc := providerService(repo)
	_, _, err := svc.List(context.Background(), "ou", 10, 0)
	require.ErrorIs(t, err, assert.AnError)
	_, err = svc.Get(context.Background(), "ou", "Bad Handle")
	require.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)
	err = svc.Delete(context.Background(), "ou", "Bad Handle")
	require.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)
	assert.Empty(t, repo.GetCalls())
	assert.Empty(t, repo.DeleteCalls())
}

// The Tx functions validate as Create and Update do, and read the provider's template through the caller's
// transaction, so a template created earlier in the same transaction counts.
func TestLLMProviderTxFunctionsReadTheTemplateThroughTheTransaction(t *testing.T) {
	sameTx := &gorm.DB{}
	templates := NewLLMProviderTemplateService(&repomocks.LLMProviderTemplateRepositoryMock{
		GetFunc: func(context.Context, string, string) (*models.LLMProviderTemplateResponse, error) {
			return nil, utils.ErrLLMProviderTemplateNotFound
		},
		LockTxFunc: func(_ context.Context, tx *gorm.DB, _ uuid.UUID, handle string) (*models.LLMProviderTemplate, error) {
			if tx != sameTx {
				return nil, utils.ErrLLMProviderTemplateNotFound
			}
			return &models.LLMProviderTemplate{Handle: handle, Metadata: json.RawMessage(`{"endpointUrl":"https://new.example.com"}`)}, nil
		},
	})
	var created, updated repositories.LLMProviderInput
	repo := &repomocks.LLMProviderRepositoryMock{
		CreateTxFunc: func(_ context.Context, tx *gorm.DB, _ uuid.UUID, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			require.Same(t, sameTx, tx)
			created = in
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
		UpdateTxFunc: func(_ context.Context, tx *gorm.DB, _ uuid.UUID, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			require.Same(t, sameTx, tx)
			updated = in
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
	}
	svc := NewLLMProviderService(repo, templates)
	in := repositories.LLMProviderInput{Handle: "p", DisplayName: "P", Template: "just-made", CreatedBy: "gateway"}

	_, err := svc.CreateTx(context.Background(), sameTx, uuid.New(), in)
	require.NoError(t, err)
	assert.Equal(t, "https://new.example.com", created.Upstream.Main.URL)
	assert.Equal(t, "gateway", created.CreatedBy, "CreateTx keeps the creator it is given")
	_, err = svc.UpdateTx(context.Background(), sameTx, uuid.New(), in)
	require.NoError(t, err)
	assert.Equal(t, "p", updated.Handle)

	_, err = svc.CreateTx(context.Background(), sameTx, uuid.New(), repositories.LLMProviderInput{Handle: "bad handle", Template: "just-made"})
	assert.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)
}

// A provider written in a transaction locks its organization template there, so the template cannot be deleted
// before the provider that names it commits; a built-in template has no row to lock.
func TestLLMProviderTxFunctionsLockTheirTemplate(t *testing.T) {
	tmplRepo := &repomocks.LLMProviderTemplateRepositoryMock{
		LockTxFunc: func(_ context.Context, _ *gorm.DB, _ uuid.UUID, handle string) (*models.LLMProviderTemplate, error) {
			return &models.LLMProviderTemplate{Handle: handle, Metadata: json.RawMessage(`{"endpointUrl":"https://own.example.com"}`)}, nil
		},
	}
	repo := &repomocks.LLMProviderRepositoryMock{
		CreateTxFunc: func(_ context.Context, _ *gorm.DB, _ uuid.UUID, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
		UpdateTxFunc: func(_ context.Context, _ *gorm.DB, _ uuid.UUID, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
	}
	svc := NewLLMProviderService(repo, NewLLMProviderTemplateService(tmplRepo))
	tx, org := &gorm.DB{}, uuid.New()

	_, err := svc.CreateTx(context.Background(), tx, org, repositories.LLMProviderInput{Handle: "p", Template: "own"})
	require.NoError(t, err)
	_, err = svc.UpdateTx(context.Background(), tx, org, repositories.LLMProviderInput{Handle: "p", Template: "own"})
	require.NoError(t, err)
	require.Len(t, tmplRepo.LockTxCalls(), 2)
	assert.Same(t, tx, tmplRepo.LockTxCalls()[0].Tx)
	assert.Equal(t, org, tmplRepo.LockTxCalls()[0].OrgID)

	assert.Empty(t, tmplRepo.GetTxCalls(), "the locked row is used, not read again")

	_, err = svc.CreateTx(context.Background(), tx, org, repositories.LLMProviderInput{Handle: "q", Template: "openai"})
	require.NoError(t, err)
	assert.Len(t, tmplRepo.LockTxCalls(), 2, "a built-in template is not locked")
}

// Filling a provider from its template leaves the caller's input as it was, so a transaction run again, such as
// a retry after a lock conflict, starts from what the caller sent and not from the last attempt's values.
func TestLLMProviderCreateTxLeavesTheInputAlone(t *testing.T) {
	repo := &repomocks.LLMProviderRepositoryMock{
		CreateTxFunc: func(_ context.Context, _ *gorm.DB, _ uuid.UUID, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			assert.Equal(t, "https://api.openai.com/v1", in.Upstream.Main.URL)
			assert.Equal(t, "Bearer sk-1", *in.Upstream.Main.Auth.Value)
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
	}
	svc := NewLLMProviderService(repo, NewLLMProviderTemplateService(&repomocks.LLMProviderTemplateRepositoryMock{}))
	in := repositories.LLMProviderInput{
		Handle: "p", DisplayName: "P", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{Auth: &models.LLMProviderEndpointAuth{Value: ptr("sk-1")}}},
	}
	for range 2 {
		_, err := svc.CreateTx(context.Background(), &gorm.DB{}, uuid.New(), in)
		require.NoError(t, err)
	}
	assert.Empty(t, in.Upstream.Main.URL, "the caller's endpoint keeps no template default")
	assert.Equal(t, "sk-1", *in.Upstream.Main.Auth.Value, "the caller's credential gets no template prefix")
}

// A failure reading the template is reported as itself, not as an unknown template, and writes nothing; a
// failure writing the provider keeps its identity and names the operation.
func TestLLMProviderTxFunctionsKeepUnexpectedErrors(t *testing.T) {
	boom := errors.New("connection reset")
	var writes int
	repo := &repomocks.LLMProviderRepositoryMock{
		CreateTxFunc: func(context.Context, *gorm.DB, uuid.UUID, repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			writes++
			return nil, boom
		},
	}
	failing := NewLLMProviderTemplateService(&repomocks.LLMProviderTemplateRepositoryMock{
		LockTxFunc: func(context.Context, *gorm.DB, uuid.UUID, string) (*models.LLMProviderTemplate, error) {
			return nil, boom
		},
	})
	in := repositories.LLMProviderInput{Handle: "p", DisplayName: "P", Template: "own"}
	_, err := NewLLMProviderService(repo, failing).CreateTx(context.Background(), &gorm.DB{}, uuid.New(), in)
	require.ErrorIs(t, err, boom)
	assert.Nil(t, httpx.IsValidationError(err), "not reported as an unknown template")
	assert.Zero(t, writes)

	in.Template = "openai"
	_, err = NewLLMProviderService(repo, failing).CreateTx(context.Background(), &gorm.DB{}, uuid.New(), in)
	require.ErrorIs(t, err, boom)
	assert.Contains(t, err.Error(), `creating LLM provider "p"`)
}

// A new provider that brings no specification starts with its template's uploaded one; one that brings its own
// keeps it, and an update never takes the template's.
func TestLLMProviderCreateTakesTheTemplateSpecification(t *testing.T) {
	tmpl := &models.LLMProviderTemplateResponse{Handle: "own", Metadata: &models.LLMProviderTemplateMetadata{
		EndpointURL: "https://api.acme.example/v1", OpenAPISpec: "openapi: 3.0.0\n",
	}}
	in := func(spec string) repositories.LLMProviderInput {
		return repositories.LLMProviderInput{Handle: "p", DisplayName: "x", Template: "own", OpenAPI: spec}
	}

	var got repositories.LLMProviderInput
	_, err := providerServiceWithTemplate(storing(&got), tmpl).Create(context.Background(), "ou", in(""))
	require.NoError(t, err)
	assert.Equal(t, "openapi: 3.0.0\n", got.OpenAPI)

	_, err = providerServiceWithTemplate(storing(&got), tmpl).Create(context.Background(), "ou", in("swagger: '2.0'\n"))
	require.NoError(t, err)
	assert.Equal(t, "swagger: '2.0'\n", got.OpenAPI)

	repo := &repomocks.LLMProviderRepositoryMock{
		UpdateFunc: func(_ context.Context, _ string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			got = in
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
	}
	_, err = providerServiceWithTemplate(repo, tmpl).Update(context.Background(), "ou", in(""))
	require.NoError(t, err)
	assert.Empty(t, got.OpenAPI, "an update keeps what the caller sent")
}
