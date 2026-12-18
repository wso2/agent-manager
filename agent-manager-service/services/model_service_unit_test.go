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
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/modelv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// validModel is a Model input the core accepts: one target, the built-in endpoint.
func validModel() repositories.ModelInput {
	return repositories.ModelInput{
		Handle: "gpt-4o", DisplayName: "GPT 4o", Version: "v1.0", ModelName: "gpt-4o",
		Targets: []repositories.ModelTargetInput{{Provider: "openai-prod", Name: "gpt-4o"}},
	}
}

func validEndpoint() repositories.ModelEndpointInput {
	return repositories.ModelEndpointInput{Handle: "partners", DisplayName: "Partners", Version: "v1.0", Context: "/partners/v1"}
}

// stubChecker answers the module's check with err and records what it was asked.
type stubChecker struct {
	err           error
	before, after modkit.Model
	endpoint      modkit.ModelEndpoint
	opts          modelv1.Options
	calls         int
}

func (c *stubChecker) CheckModelUpdate(_ context.Context, _ string, before, after modkit.Model, opts modelv1.Options) error {
	c.calls++
	c.before, c.after, c.opts = before, after, opts
	return c.err
}

func (c *stubChecker) CheckModelEndpointUpdate(_ context.Context, _ string, _, after modkit.ModelEndpoint, opts modelv1.Options) error {
	c.calls++
	c.endpoint, c.opts = after, opts
	return c.err
}

// modelSvc is the Model service over the mocks, asking checker (none when nil).
func modelSvc(m *repomocks.ModelRepositoryMock, e *repomocks.ModelEndpointRepositoryMock, checker modelv1.Checker) *modelService {
	return &modelService{models: m, endpoints: e, checker: func() (modelv1.Checker, bool) {
		return checker, checker != nil
	}}
}

// invalidReason is the reason of a 400, failing the test if err is not one.
func invalidReason(t *testing.T, err error) string {
	t.Helper()
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	var v *httpx.ValidationError
	require.True(t, errors.As(err, &v))
	return v.Reason
}

func TestCreateModelChecksTheModel(t *testing.T) {
	long := strings.Repeat("x", 257)
	cases := []struct {
		name   string
		change func(*repositories.ModelInput)
		reason string
	}{
		{"handle with capitals", func(in *repositories.ModelInput) { in.Handle = "GPT" }, "metadata.name"},
		{"handle over 63 characters", func(in *repositories.ModelInput) { in.Handle = strings.Repeat("a", 64) }, "metadata.name"},
		{"display name with a slash", func(in *repositories.ModelInput) { in.DisplayName = "a/b" }, "spec.displayName"},
		{"version", func(in *repositories.ModelInput) { in.Version = "1.0" }, "spec.version"},
		{"version over 30 characters", func(in *repositories.ModelInput) {
			in.Version = "v" + strings.Repeat("1", 28) + ".0"
		}, "at most 30 characters"},
		{"no model name", func(in *repositories.ModelInput) { in.ModelName = "" }, "spec.modelName"},
		{"model name too long", func(in *repositories.ModelInput) { in.ModelName = long }, "spec.modelName"},
		{"description too long", func(in *repositories.ModelInput) { in.Description = strings.Repeat("d", 1001) }, "spec.description"},
		{"no targets", func(in *repositories.ModelInput) { in.Targets = nil }, "at least one target"},
		{"an endpoint twice", func(in *repositories.ModelInput) { in.Endpoints = []string{"a", "a"} }, `names "a" twice`},
		{"a target with no provider", func(in *repositories.ModelInput) { in.Targets[0].Provider = " " }, "spec.targets[0].provider"},
		{"a target with no name", func(in *repositories.ModelInput) { in.Targets[0].Name = "" }, "spec.targets[0].name"},
		{"a bad alias", func(in *repositories.ModelInput) { in.Targets[0].Alias = "a b" }, "spec.targets[0].alias"},
		{"the same provider and name twice", func(in *repositories.ModelInput) {
			in.Targets = append(in.Targets, in.Targets[0])
			in.Routing = &models.ModelRouting{Policy: models.ModelRoutingPolicy{Name: "model-round-robin", Version: "v1"}}
		}, "already a target"},
		{"two targets with one routing name", func(in *repositories.ModelInput) {
			in.Targets = append(in.Targets, repositories.ModelTargetInput{Provider: "azure", Name: "gpt-4o"})
			in.Routing = &models.ModelRouting{Policy: models.ModelRoutingPolicy{Name: "model-round-robin", Version: "v1"}}
		}, "give one of them an alias"},
		{"two targets and no routing", func(in *repositories.ModelInput) {
			in.Targets = append(in.Targets, repositories.ModelTargetInput{Provider: "azure", Name: "gpt-4o", Alias: "az"})
		}, "spec.routing is required"},
		{"a router name that is not a policy name", func(in *repositories.ModelInput) {
			in.Routing = &models.ModelRouting{Policy: models.ModelRoutingPolicy{Name: "Model Failover", Version: "v1"}}
		}, "spec.routing.policy.name"},
		{"a router name over 100 characters", func(in *repositories.ModelInput) {
			in.Routing = &models.ModelRouting{Policy: models.ModelRoutingPolicy{Name: strings.Repeat("r", 101), Version: "v1"}}
		}, "at most 100 characters"},
		{"a router version that is not a major", func(in *repositories.ModelInput) {
			in.Routing = &models.ModelRouting{Policy: models.ModelRoutingPolicy{Name: "model-failover", Version: "v1.0"}}
		}, "major version"},
		{"a router at the wrong version", func(in *repositories.ModelInput) {
			in.Routing = &models.ModelRouting{Policy: models.ModelRoutingPolicy{Name: "model-round-robin", Version: "v0"}}
		}, "must be v1"},
		{"routing params naming no target", func(in *repositories.ModelInput) {
			in.Routing = &models.ModelRouting{
				Policy: models.ModelRoutingPolicy{Name: "model-weighted-round-robin", Version: "v1"},
				Params: map[string]any{"models": []any{map[string]any{"model": "gpt-5", "weight": 1}}},
			}
		}, `name "gpt-5"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validModel()
			tc.change(&in)
			repo := &repomocks.ModelRepositoryMock{}
			_, err := modelSvc(repo, nil, nil).CreateModel(context.Background(), "org", in)
			assert.Contains(t, invalidReason(t, err), tc.reason)
			assert.Empty(t, repo.CreateCalls(), "a refused Model is not written")
		})
	}
}

// Any routing policy the catalog offers is accepted at any major, with its own params; only the two routers the
// gateways ship keep their one version.
func TestCreateModelTakesAnyRoutingPolicy(t *testing.T) {
	var got repositories.ModelInput
	repo := &repomocks.ModelRepositoryMock{
		CreateFunc: func(_ context.Context, _ string, in repositories.ModelInput) (*models.ModelResponse, error) {
			got = in
			return &models.ModelResponse{Handle: in.Handle}, nil
		},
	}
	in := validModel()
	in.Targets = append(in.Targets, repositories.ModelTargetInput{Provider: "azure", Name: "gpt-4o", Alias: "az"})
	in.Routing = &models.ModelRouting{
		Policy: models.ModelRoutingPolicy{Name: "model-failover", Version: "v2"},
		Params: map[string]any{"defaultModel": "az", "retries": 2},
	}

	_, err := modelSvc(repo, nil, nil).CreateModel(context.Background(), "org", in)

	require.NoError(t, err)
	require.NotNil(t, got.Routing)
	assert.Equal(t, models.ModelRoutingPolicy{Name: "model-failover", Version: "v2"}, got.Routing.Policy)
	assert.Equal(t, map[string]any{"defaultModel": "az", "retries": 2}, got.Routing.Params)

	in.Routing.Params = map[string]any{"defaultModel": "gpt-5"}
	_, err = modelSvc(repo, nil, nil).CreateModel(context.Background(), "org", in)
	assert.Contains(t, invalidReason(t, err), `name "gpt-5"`, "its params still name only targets")
}

func TestCreateModelDefaultsToTheBuiltInEndpoint(t *testing.T) {
	var got repositories.ModelInput
	repo := &repomocks.ModelRepositoryMock{
		CreateFunc: func(_ context.Context, _ string, in repositories.ModelInput) (*models.ModelResponse, error) {
			got = in
			return &models.ModelResponse{Handle: in.Handle}, nil
		},
	}
	in := validModel()
	in.CreatedBy = "someone else"
	in.Targets = append(in.Targets, repositories.ModelTargetInput{Provider: "azure", Name: "gpt-4o", Alias: "az"})
	in.Routing = &models.ModelRouting{
		Policy: models.ModelRoutingPolicy{Name: "model-weighted-round-robin", Version: "v1"},
		Params: map[string]any{"models": []any{map[string]any{"model": "az", "weight": 1}, map[string]any{"model": "gpt-4o"}}},
	}

	_, err := modelSvc(repo, nil, nil).CreateModel(context.Background(), "org", in)

	require.NoError(t, err)
	assert.Equal(t, []string{models.BuiltInModelEndpointHandle}, got.Endpoints)
	assert.Empty(t, got.CreatedBy, "the creator is the caller, never the request's")
}

// An update is checked by the module that serves Models, with the stored Model and the one the update makes,
// before anything is written; its refusal writes nothing.
func TestUpdateModelAsksTheModuleFirst(t *testing.T) {
	stored := &models.ModelResponse{UUID: "m-1", OrgID: "org-id", Handle: "gpt-4o", ModelName: "gpt-4o"}
	resolved := &models.ModelResponse{Handle: "gpt-4o", ModelName: "gpt-4o-mini"}
	repo := func() *repomocks.ModelRepositoryMock {
		return &repomocks.ModelRepositoryMock{
			GetFunc: func(context.Context, string, string) (*models.ModelResponse, error) { return stored, nil },
			ResolveFunc: func(context.Context, string, repositories.ModelInput) (*models.ModelResponse, error) {
				r := *resolved
				return &r, nil
			},
			UpdateFunc: func(_ context.Context, _ string, in repositories.ModelInput) (*models.ModelResponse, error) {
				return &models.ModelResponse{Handle: in.Handle}, nil
			},
		}
	}

	t.Run("a refusal writes nothing", func(t *testing.T) {
		r := repo()
		refusal := &modelv1.Refusal{Code: "MODEL_IN_USE", Message: "no"}
		checker := &stubChecker{err: refusal}
		_, err := modelSvc(r, nil, checker).UpdateModel(context.Background(), "org", validModel(), modelv1.Options{Force: true})
		require.ErrorIs(t, err, refusal)
		assert.Empty(t, r.UpdateCalls())
		assert.Equal(t, "m-1", checker.before.ID)
		assert.Equal(t, "m-1", checker.after.ID, "the updated Model keeps the stored id")
		assert.Equal(t, "gpt-4o-mini", checker.after.ModelName)
		assert.True(t, checker.opts.Force)
	})

	t.Run("an accepted update is written", func(t *testing.T) {
		r := repo()
		_, err := modelSvc(r, nil, &stubChecker{}).UpdateModel(context.Background(), "org", validModel(), modelv1.Options{})
		require.NoError(t, err)
		assert.Len(t, r.UpdateCalls(), 1)
	})

	t.Run("with no module serving Models the update is not checked", func(t *testing.T) {
		r := repo()
		_, err := modelSvc(r, nil, nil).UpdateModel(context.Background(), "org", validModel(), modelv1.Options{})
		require.NoError(t, err)
		assert.Empty(t, r.ResolveCalls())
		assert.Len(t, r.UpdateCalls(), 1)
	})

	t.Run("an invalid update is refused before the module is asked", func(t *testing.T) {
		r := repo()
		checker := &stubChecker{}
		in := validModel()
		in.Targets = nil
		_, err := modelSvc(r, nil, checker).UpdateModel(context.Background(), "org", in, modelv1.Options{})
		invalidReason(t, err)
		assert.Zero(t, checker.calls)
		assert.Empty(t, r.UpdateCalls())
	})
}

// Descriptions are counted in characters, not bytes: 512 three-byte characters fit.
func TestModelDescriptionsCountCharacters(t *testing.T) {
	in := validModel()
	in.Description = strings.Repeat("語", 512)
	repo := &repomocks.ModelRepositoryMock{
		CreateFunc: func(_ context.Context, _ string, in repositories.ModelInput) (*models.ModelResponse, error) {
			return &models.ModelResponse{Handle: in.Handle}, nil
		},
	}
	_, err := modelSvc(repo, nil, nil).CreateModel(context.Background(), "org", in)
	require.NoError(t, err)

	e := validEndpoint()
	e.Description = strings.Repeat("語", 512)
	endpoints := &repomocks.ModelEndpointRepositoryMock{
		CreateFunc: func(_ context.Context, _ string, in repositories.ModelEndpointInput) (*models.ModelEndpointResponse, error) {
			return &models.ModelEndpointResponse{Handle: in.Handle}, nil
		},
	}
	_, err = modelSvc(nil, endpoints, nil).CreateModelEndpoint(context.Background(), "org", e)
	require.NoError(t, err)
}

func TestCreateModelEndpointChecksTheEndpoint(t *testing.T) {
	cases := []struct {
		name   string
		change func(*repositories.ModelEndpointInput)
		reason string
	}{
		{"the built-in endpoint's name", func(in *repositories.ModelEndpointInput) { in.Handle = "openai" }, "built-in model endpoint"},
		{"the built-in endpoint's context", func(in *repositories.ModelEndpointInput) { in.Context = "/openai/v1" }, "built-in endpoint's"},
		{"a path under the built-in endpoint's context", func(in *repositories.ModelEndpointInput) {
			in.Context = "/openai/v1/chat"
		}, "built-in endpoint's"},
		{"a description over 512 characters", func(in *repositories.ModelEndpointInput) {
			in.Description = strings.Repeat("語", 513)
		}, "spec.description"},
		{"handle with an underscore", func(in *repositories.ModelEndpointInput) { in.Handle = "a_b" }, "metadata.name"},
		{"version", func(in *repositories.ModelEndpointInput) { in.Version = "v1" }, "spec.version"},
		{"version over 30 characters", func(in *repositories.ModelEndpointInput) {
			in.Version = "v" + strings.Repeat("1", 28) + ".0"
		}, "at most 30 characters"},
		{"root context", func(in *repositories.ModelEndpointInput) { in.Context = "/" }, "spec.context"},
		{"context without a leading slash", func(in *repositories.ModelEndpointInput) { in.Context = "partners" }, "spec.context"},
		{"context over 200 characters", func(in *repositories.ModelEndpointInput) {
			in.Context = "/" + strings.Repeat("a", 200)
		}, "at most 200 characters"},
		{"inbound format", func(in *repositories.ModelEndpointInput) { in.InboundFormat = "bedrock" }, "spec.inboundFormat"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validEndpoint()
			tc.change(&in)
			repo := &repomocks.ModelEndpointRepositoryMock{}
			_, err := modelSvc(nil, repo, nil).CreateModelEndpoint(context.Background(), "org", in)
			assert.Contains(t, invalidReason(t, err), tc.reason)
			assert.Empty(t, repo.CreateCalls())
		})
	}
}

func TestCreateModelEndpointNormalizesIt(t *testing.T) {
	var got repositories.ModelEndpointInput
	repo := &repomocks.ModelEndpointRepositoryMock{
		CreateFunc: func(_ context.Context, _ string, in repositories.ModelEndpointInput) (*models.ModelEndpointResponse, error) {
			got = in
			return &models.ModelEndpointResponse{}, nil
		},
	}
	in := validEndpoint()
	in.Context = " /partners/v1/ "
	in.CreatedBy = "someone else"

	_, err := modelSvc(nil, repo, nil).CreateModelEndpoint(context.Background(), "org", in)

	require.NoError(t, err)
	assert.Equal(t, "/partners/v1", got.Context, "a trailing slash is dropped")
	assert.Equal(t, models.ModelInboundOpenAI, got.InboundFormat, "the inbound format defaults to openai")
	assert.Empty(t, got.CreatedBy)

	in = validEndpoint()
	in.Context = "/" + strings.Repeat("a", 199)
	_, err = modelSvc(nil, repo, nil).CreateModelEndpoint(context.Background(), "org", in)
	require.NoError(t, err, "a 200-character context is accepted")
}

func TestUpdateModelEndpoint(t *testing.T) {
	stored := &models.ModelEndpointResponse{UUID: "e-1", OrgID: "org-id", Handle: "partners", Context: "/partners/v1", InboundFormat: "openai"}
	repo := func(before *models.ModelEndpointResponse) *repomocks.ModelEndpointRepositoryMock {
		return &repomocks.ModelEndpointRepositoryMock{
			GetFunc: func(context.Context, string, string) (*models.ModelEndpointResponse, error) { return before, nil },
			UpdateFunc: func(context.Context, string, repositories.ModelEndpointInput) (*models.ModelEndpointResponse, error) {
				return &models.ModelEndpointResponse{}, nil
			},
		}
	}

	t.Run("the built-in endpoint is read-only", func(t *testing.T) {
		builtIn := models.BuiltInModelEndpoint("org-id")
		r := repo(&builtIn)
		in := validEndpoint()
		in.Handle = models.BuiltInModelEndpointHandle
		_, err := modelSvc(nil, r, &stubChecker{}).UpdateModelEndpoint(context.Background(), "org", in, modelv1.Options{})
		require.ErrorIs(t, err, utils.ErrModelEndpointBuiltIn)
		assert.Empty(t, r.UpdateCalls())
	})

	t.Run("the module is asked with the endpoint the update makes", func(t *testing.T) {
		r := repo(stored)
		refusal := &modelv1.Refusal{Code: "MODEL_ENDPOINT_UNSERVABLE", Message: "no"}
		checker := &stubChecker{err: refusal}
		in := validEndpoint()
		in.InboundFormat = models.ModelInboundAnthropic
		_, err := modelSvc(nil, r, checker).UpdateModelEndpoint(context.Background(), "org", in, modelv1.Options{})
		require.ErrorIs(t, err, refusal)
		assert.Equal(t, "e-1", checker.endpoint.ID)
		assert.Equal(t, models.ModelInboundAnthropic, checker.endpoint.InboundFormat)
		assert.Empty(t, r.UpdateCalls())
	})

	t.Run("an accepted update is written", func(t *testing.T) {
		r := repo(stored)
		_, err := modelSvc(nil, r, &stubChecker{}).UpdateModelEndpoint(context.Background(), "org", validEndpoint(), modelv1.Options{})
		require.NoError(t, err)
		assert.Len(t, r.UpdateCalls(), 1)
	})
}

// Only a gateway's push writes the built-in endpoint, through the module's transactional writes; a user's create
// may not.
func TestModuleWritesMayUseTheBuiltInEndpoint(t *testing.T) {
	repo := &repomocks.ModelEndpointRepositoryMock{
		CreateTxFunc: func(context.Context, *gorm.DB, uuid.UUID, repositories.ModelEndpointInput) (*models.ModelEndpointResponse, error) {
			return &models.ModelEndpointResponse{}, nil
		},
	}
	in := repositories.ModelEndpointInput{
		Handle: models.BuiltInModelEndpointHandle, DisplayName: "OpenAI", Version: "v1.0", Context: models.BuiltInModelEndpointContext,
		CreatedBy: "gateway-import",
	}
	_, err := modelSvc(nil, repo, nil).CreateModelEndpointTx(context.Background(), nil, uuid.New(), in)
	require.NoError(t, err)
	require.Len(t, repo.CreateTxCalls(), 1)
	assert.Equal(t, "gateway-import", repo.CreateTxCalls()[0].In.CreatedBy, "a module's write keeps its creator")

	_, err = modelSvc(nil, repo, nil).CreateModelEndpoint(context.Background(), "org", in)
	invalidReason(t, err)
}

func TestListModelsPages(t *testing.T) {
	all := []*models.ModelResponse{{Handle: "a"}, {Handle: "b"}, {Handle: "c"}}
	repo := &repomocks.ModelRepositoryMock{
		ListFunc: func(_ context.Context, _ string, filter repositories.ModelFilter) ([]*models.ModelResponse, error) {
			assert.Equal(t, "openai-prod", filter.Provider)
			return all, nil
		},
	}
	got, total, err := modelSvc(repo, nil, nil).ListModels(context.Background(), "org", repositories.ModelFilter{Provider: "openai-prod"}, 2, 1)
	require.NoError(t, err)
	assert.Equal(t, int32(3), total)
	require.Len(t, got, 2)
	assert.Equal(t, "b", got[0].Handle)

	got, total, err = modelSvc(repo, nil, nil).ListModels(context.Background(), "org", repositories.ModelFilter{Provider: "openai-prod"}, 10, 5)
	require.NoError(t, err)
	assert.Equal(t, int32(3), total)
	assert.Empty(t, got, "an offset past the end is an empty page")
}
