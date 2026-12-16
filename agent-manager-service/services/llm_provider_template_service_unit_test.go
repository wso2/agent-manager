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

func handlesOf(templates []*models.LLMProviderTemplateResponse) []string {
	out := make([]string, 0, len(templates))
	for _, t := range templates {
		out = append(out, t.Handle)
	}
	return out
}

// A page runs over the built-in templates and then the organization's, and
// the total counts both.
func TestLLMProviderTemplateListPagesAcrossBuiltInAndOwn(t *testing.T) {
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		ListFunc: func(context.Context, string) ([]*models.LLMProviderTemplateResponse, error) {
			return []*models.LLMProviderTemplateResponse{{Handle: "mine-1"}, {Handle: "mine-2"}}, nil
		},
	}
	svc := NewLLMProviderTemplateService(repo)
	builtIn := len(models.BuiltInLLMProviderTemplates())

	page, total, err := svc.List(context.Background(), "ou", 2, int32(builtIn-1))
	require.NoError(t, err)
	assert.EqualValues(t, builtIn+2, total)
	assert.Equal(t, []string{"mistralai", "mine-1"}, handlesOf(page))
	assert.True(t, page[0].BuiltIn)
	assert.False(t, page[1].BuiltIn)

	past, total, err := svc.List(context.Background(), "ou", 10, 100)
	require.NoError(t, err)
	assert.Empty(t, past)
	assert.EqualValues(t, builtIn+2, total)
}

// A built-in template is served without the repository and cannot be
// created over, changed or deleted.
func TestLLMProviderTemplateBuiltInsAreReadOnly(t *testing.T) {
	svc := NewLLMProviderTemplateService(&repomocks.LLMProviderTemplateRepositoryMock{})
	ctx := context.Background()

	got, err := svc.Get(ctx, "ou", "openai")
	require.NoError(t, err)
	assert.True(t, got.BuiltIn)
	assert.Equal(t, "https://api.openai.com/v1", got.Metadata.EndpointURL)

	in := repositories.LLMProviderTemplateInput{Handle: "openai", DisplayName: "Mine"}
	_, err = svc.Create(ctx, "ou", in)
	assert.ErrorIs(t, err, utils.ErrLLMProviderTemplateReadOnly)
	_, err = svc.Update(ctx, "ou", in)
	assert.ErrorIs(t, err, utils.ErrLLMProviderTemplateReadOnly)
	assert.ErrorIs(t, svc.Delete(ctx, "ou", "openai"), utils.ErrLLMProviderTemplateReadOnly)
}

// A handle that is not one the API can address is refused before the repository.
func TestLLMProviderTemplateRefusesABadHandle(t *testing.T) {
	svc := NewLLMProviderTemplateService(&repomocks.LLMProviderTemplateRepositoryMock{})
	_, err := svc.Create(context.Background(), "ou", repositories.LLMProviderTemplateInput{Handle: "bad handle!", DisplayName: "x"})
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	_, err = svc.Get(context.Background(), "ou", "")
	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// Changing a built-in template's returned value does not change the next caller's.
func TestBuiltInLLMProviderTemplatesAreCopies(t *testing.T) {
	first := models.BuiltInLLMProviderTemplates()
	first[0].Metadata.Auth.Header = "tampered"
	again, ok := models.BuiltInLLMProviderTemplate(first[0].Handle)
	require.True(t, ok)
	assert.Equal(t, "Authorization", again.Metadata.Auth.Header)
}

// The Tx functions check what the REST ones check, then write through the caller's transaction.
func TestLLMProviderTemplateTxFunctionsValidate(t *testing.T) {
	var created, updated int
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		CreateTxFunc: func(_ context.Context, _ *gorm.DB, _ uuid.UUID, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
			created++
			return &models.LLMProviderTemplateResponse{Handle: in.Handle}, nil
		},
		UpdateTxFunc: func(_ context.Context, _ *gorm.DB, _ uuid.UUID, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
			updated++
			return &models.LLMProviderTemplateResponse{Handle: in.Handle}, nil
		},
	}
	svc := NewLLMProviderTemplateService(repo)
	ctx, org := context.Background(), uuid.New()

	_, err := svc.CreateTx(ctx, nil, org, repositories.LLMProviderTemplateInput{Handle: "openai"})
	require.ErrorIs(t, err, utils.ErrLLMProviderTemplateReadOnly)
	_, err = svc.UpdateTx(ctx, nil, org, repositories.LLMProviderTemplateInput{Handle: "a b"})
	require.Error(t, err)
	assert.NotNil(t, httpx.IsValidationError(err))
	assert.Zero(t, created+updated, "nothing is written when the check fails")

	_, err = svc.CreateTx(ctx, nil, org, repositories.LLMProviderTemplateInput{Handle: "mine"})
	require.NoError(t, err)
	_, err = svc.UpdateTx(ctx, nil, org, repositories.LLMProviderTemplateInput{Handle: "mine"})
	require.NoError(t, err)
	assert.Equal(t, 1, created)
	assert.Equal(t, 1, updated)
}

// GetTx answers a built-in template from memory and the organization's through the transaction.
func TestLLMProviderTemplateGetTx(t *testing.T) {
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		GetTxFunc: func(_ context.Context, _ *gorm.DB, _ uuid.UUID, handle string) (*models.LLMProviderTemplateResponse, error) {
			return &models.LLMProviderTemplateResponse{Handle: handle}, nil
		},
	}
	svc := NewLLMProviderTemplateService(repo)
	got, err := svc.GetTx(context.Background(), nil, uuid.New(), "openai")
	require.NoError(t, err)
	assert.True(t, got.BuiltIn)
	assert.Empty(t, repo.GetTxCalls())
	got, err = svc.GetTx(context.Background(), nil, uuid.New(), "mine")
	require.NoError(t, err)
	assert.Equal(t, "mine", got.Handle)
	assert.Len(t, repo.GetTxCalls(), 1)
}

// The Tx functions pass the caller's transaction and organization through, and keep an unexpected repository
// error as itself, naming the operation, instead of turning it into not-found.
func TestLLMProviderTemplateTxFunctionsPassThroughAndKeepErrors(t *testing.T) {
	tx, org := &gorm.DB{}, uuid.New()
	boom := errors.New("connection reset")
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		GetTxFunc: func(_ context.Context, got *gorm.DB, gotOrg uuid.UUID, _ string) (*models.LLMProviderTemplateResponse, error) {
			assert.Same(t, tx, got)
			assert.Equal(t, org, gotOrg)
			return nil, boom
		},
		CreateTxFunc: func(context.Context, *gorm.DB, uuid.UUID, repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
			return nil, boom
		},
		UpdateTxFunc: func(context.Context, *gorm.DB, uuid.UUID, repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
			return nil, utils.ErrLLMProviderTemplateNotFound
		},
	}
	svc := NewLLMProviderTemplateService(repo)
	_, err := svc.GetTx(context.Background(), tx, org, "mine")
	require.ErrorIs(t, err, boom)
	assert.NotErrorIs(t, err, utils.ErrLLMProviderTemplateNotFound)
	assert.Contains(t, err.Error(), `reading LLM provider template "mine"`)
	_, err = svc.CreateTx(context.Background(), tx, org, repositories.LLMProviderTemplateInput{Handle: "mine"})
	require.ErrorIs(t, err, boom)
	assert.Contains(t, err.Error(), `creating LLM provider template "mine"`)
	_, err = svc.UpdateTx(context.Background(), tx, org, repositories.LLMProviderTemplateInput{Handle: "mine"})
	require.ErrorIs(t, err, utils.ErrLLMProviderTemplateNotFound, "an expected error keeps its identity")
}

// A malformed handle is refused before any lookup.
func TestLLMProviderTemplateTxLookupsRefuseABadHandle(t *testing.T) {
	repo := &repomocks.LLMProviderTemplateRepositoryMock{}
	svc := NewLLMProviderTemplateService(repo)
	_, err := svc.GetTx(context.Background(), &gorm.DB{}, uuid.New(), "a b")
	assert.NotNil(t, httpx.IsValidationError(err))
	_, err = svc.LockTx(context.Background(), &gorm.DB{}, uuid.New(), "a b")
	assert.NotNil(t, httpx.IsValidationError(err))
	assert.Empty(t, repo.GetTxCalls())
	assert.Empty(t, repo.LockTxCalls())
}

// A template keeps an uploaded specification up to the limit and refuses a larger one before the repository, on
// the REST and the Tx paths alike.
func TestLLMProviderTemplateLimitsTheSpecification(t *testing.T) {
	var stored []string
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		CreateFunc: func(_ context.Context, _ string, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
			stored = append(stored, in.Metadata.OpenAPISpec)
			return &models.LLMProviderTemplateResponse{Handle: in.Handle, Metadata: in.Metadata}, nil
		},
		UpdateTxFunc: func(_ context.Context, _ *gorm.DB, _ uuid.UUID, in repositories.LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
			stored = append(stored, in.Metadata.OpenAPISpec)
			return &models.LLMProviderTemplateResponse{Handle: in.Handle}, nil
		},
	}
	svc := NewLLMProviderTemplateService(repo)
	withSpec := func(spec string) repositories.LLMProviderTemplateInput {
		return repositories.LLMProviderTemplateInput{
			Handle: "acme", DisplayName: "Acme", Metadata: &models.LLMProviderTemplateMetadata{OpenAPISpec: spec},
		}
	}
	atLimit := strings.Repeat("x", maxTemplateOpenAPI)

	got, err := svc.Create(context.Background(), "ou", withSpec(atLimit))
	require.NoError(t, err)
	assert.Len(t, got.Metadata.OpenAPISpec, maxTemplateOpenAPI)

	_, err = svc.Create(context.Background(), "ou", withSpec(atLimit+"x"))
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	_, err = svc.UpdateTx(context.Background(), nil, uuid.New(), withSpec(atLimit+"x"))
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Len(t, stored, 1, "a specification over the limit never reaches the repository")
}
