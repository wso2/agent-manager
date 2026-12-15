// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// llmRenameFixture is an internal agent with one LLM config in dev (the pipeline's first
// environment) and stage, each served by its own proxy on a managed gateway. The fake
// OpenChoreo client keeps the Component and each ReleaseBinding as remove-then-upsert would.
type llmRenameFixture struct {
	f          *llmPlacementFixture
	config     *models.AgentConfiguration
	envNames   map[string]string
	rows       []models.AgentEnvConfigVariable
	component  []client.EnvVar
	bindings   map[string][]client.EnvVar
	writes     int
	failWrite  map[string]error
	renamedTo  map[string]string
	lastTx     *mcpRenameCommitTx
	pipelineFn func() (*models.DeploymentPipelineResponse, error)
}

func newLLMRenameFixture(t *testing.T) *llmRenameFixture {
	t.Helper()
	f := newLLMPlacementFixture(t, "dev", "stage")
	r := &llmRenameFixture{
		f:         f,
		envNames:  map[string]string{f.envs["dev"].UUID: "dev", f.envs["stage"].UUID: "stage"},
		bindings:  map[string][]client.EnvVar{},
		failWrite: map[string]error{},
		pipelineFn: func() (*models.DeploymentPipelineResponse, error) {
			return &models.DeploymentPipelineResponse{PromotionPaths: []models.PromotionPath{{
				SourceEnvironmentRef: "dev", TargetEnvironmentRefs: []models.TargetEnvironmentRef{{Name: "stage"}},
			}}}, nil
		},
	}

	proxies := map[string]*models.LLMProxy{}
	r.config = &models.AgentConfiguration{UUID: uuid.New(), OUID: llmPlacementOU, ProjectName: "proj", AgentID: "agent", Name: "openai"}
	for _, env := range []string{"dev", "stage"} {
		ctxPath := "/" + env + "-proxy"
		proxy := &models.LLMProxy{UUID: uuid.New(), Handle: env + "-proxy", Configuration: models.LLMProxyConfig{Context: &ctxPath}}
		proxies[proxy.Handle] = proxy
		f.placedOn[proxy.UUID] = &models.Gateway{
			UUID: uuid.New(), Hosting: models.GatewayHostingManaged, RuntimeURL: "http://" + env + "-gw:8080",
		}
		r.config.EnvMappings = append(r.config.EnvMappings, models.EnvAgentModelMapping{EnvironmentUUID: f.env(env), LLMProxy: proxy})
		r.rows = append(r.rows,
			models.AgentEnvConfigVariable{ConfigUUID: r.config.UUID, EnvironmentUUID: f.env(env), VariableKey: "url", VariableName: "OPENAI_URL"},
			models.AgentEnvConfigVariable{
				ConfigUUID: r.config.UUID, EnvironmentUUID: f.env(env), VariableKey: "apikey", VariableName: "OPENAI_API_KEY",
				SecretReference: env + "-openai-secret",
			})
		// What the deployment carries before the rename.
		r.bindings[env] = []client.EnvVar{
			{Key: "OPENAI_URL", Value: "http://" + env + "-gw:8080" + ctxPath},
			{Key: "OPENAI_API_KEY", ValueFrom: &client.EnvVarValueFrom{SecretKeyRef: &client.SecretKeyRef{Name: env + "-openai-secret", Key: "api-key"}}},
			{Key: "AGENT_OWN_VAR", Value: "kept"},
		}
	}
	r.component = append([]client.EnvVar(nil), r.bindings["dev"]...)

	f.svc.llmProxyDeploymentService.proxyRepo = &repomocks.LLMProxyRepositoryMock{
		GetByIDFunc: func(handle, _ string) (*models.LLMProxy, error) { return proxies[handle], nil },
	}
	f.svc.envVariableRepo = &repomocks.AgentEnvConfigVariableRepositoryMock{
		ListByConfigForUpdateFunc: func(context.Context, *gorm.DB, uuid.UUID) ([]models.AgentEnvConfigVariable, error) {
			return r.rows, nil
		},
		UpdateVariableNamesFunc: func(_ context.Context, _ *gorm.DB, _ uuid.UUID, names map[string]string) error {
			r.renamedTo = names
			return nil
		},
	}
	f.svc.ocClient = &clientmocks.OpenChoreoClientMock{
		GetProjectDeploymentPipelineFunc: func(context.Context, string, string) (*models.DeploymentPipelineResponse, error) {
			return r.pipelineFn()
		},
		GetComponentBaseEnvVarsFunc: func(context.Context, string, string) ([]client.EnvVar, error) {
			return append([]client.EnvVar(nil), r.component...), nil
		},
		RemoveComponentEnvironmentVariablesFunc: func(_ context.Context, _, _, _ string, keys []string) error {
			r.writes++
			if err := r.failWrite["component-remove"]; err != nil {
				return err
			}
			r.component = mergeRenameTestVars(r.component, keys, nil)
			return nil
		},
		UpdateComponentEnvVarsFunc: func(_ context.Context, _, _, _ string, values []client.EnvVar) error {
			r.writes++
			r.component = mergeRenameTestVars(r.component, nil, values)
			return nil
		},
		ReplaceReleaseBindingEnvVarsFunc: func(_ context.Context, _, _, _, env string, keys []string, values []client.EnvVar) error {
			r.writes++
			// The write reaches OpenChoreo and then fails: rollback must cover it too.
			r.bindings[env] = mergeRenameTestVars(r.bindings[env], keys, values)
			return r.failWrite[env]
		},
	}
	return r
}

func (r *llmRenameFixture) rename(t *testing.T, overrides ...models.EnvironmentVariableConfig) error {
	t.Helper()
	r.lastTx = &mcpRenameCommitTx{onCommit: func() {}}
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &mcpRenameCommitPool{tx: r.lastTx}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	r.f.svc.db = database
	return r.f.svc.updateLLMConfigEnvironmentVariableNames(context.Background(), r.config, llmPlacementOU, "proj", "agent",
		r.envNames, platformAgentPolicy, overrides)
}

func requireVarNames(t *testing.T, vars []client.EnvVar, names ...string) {
	t.Helper()
	got := make([]string, 0, len(vars))
	for _, v := range vars {
		got = append(got, v.Key)
	}
	require.ElementsMatch(t, names, got)
}

func TestLLMConfigRename_RewritesEveryEnvironmentWithItsOwnValues(t *testing.T) {
	r := newLLMRenameFixture(t)

	require.NoError(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))

	require.Equal(t, 1, r.lastTx.commits)
	require.Equal(t, map[string]string{"url": "LLM_BASE_URL"}, r.renamedTo)
	for _, env := range []string{"dev", "stage"} {
		requireVarNames(t, r.bindings[env], "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
		require.Equal(t, "http://"+env+"-gw:8080/"+env+"-proxy", envVarByKey(t, r.bindings[env], "LLM_BASE_URL").Value)
		require.Equal(t, env+"-openai-secret", envVarByKey(t, r.bindings[env], "OPENAI_API_KEY").ValueFrom.SecretKeyRef.Name)
	}
	requireVarNames(t, r.component, "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
	require.Equal(t, "http://dev-gw:8080/dev-proxy", envVarByKey(t, r.component, "LLM_BASE_URL").Value,
		"the Component carries the first environment's values")
}

// The failure the issue reports: one environment's ReleaseBinding update fails. The caller
// gets the error, the stored names roll back, the environment already rewritten is put back,
// and retrying the same rename completes it.
func TestLLMConfigRename_BindingFailureRollsBackAndRetryCompletes(t *testing.T) {
	r := newLLMRenameFixture(t)
	stageErr := errors.New("stage ReleaseBinding update rejected")
	r.failWrite["stage"] = stageErr

	err := r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"})

	require.ErrorIs(t, err, stageErr)
	require.ErrorContains(t, err, "environment stage")
	require.Zero(t, r.lastTx.commits, "the renamed rows must not be committed")
	require.Equal(t, 1, r.lastTx.rollbacks)
	for _, env := range []string{"dev", "stage"} {
		requireVarNames(t, r.bindings[env], "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
		require.Equal(t, "http://"+env+"-gw:8080/"+env+"-proxy", envVarByKey(t, r.bindings[env], "OPENAI_URL").Value)
	}
	requireVarNames(t, r.component, "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")

	delete(r.failWrite, "stage")
	require.NoError(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))
	require.Equal(t, 1, r.lastTx.commits)
	for _, env := range []string{"dev", "stage"} {
		requireVarNames(t, r.bindings[env], "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
	}
	requireVarNames(t, r.component, "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
}

// An environment that cannot be rewritten used to be skipped with only a log line. Every value
// is now resolved first, so the rename fails with nothing written anywhere.
func TestLLMConfigRename_UnresolvableEnvironmentWritesNothing(t *testing.T) {
	cases := map[string]func(r *llmRenameFixture){
		"no stored API key reference": func(r *llmRenameFixture) {
			for i := range r.rows {
				if r.rows[i].EnvironmentUUID == r.f.env("stage") {
					r.rows[i].SecretReference = ""
				}
			}
		},
		"proxy URL unresolvable": func(r *llmRenameFixture) {
			for _, gw := range r.f.placedOn {
				if gw.RuntimeURL == "http://stage-gw:8080" {
					gw.RuntimeURL = ""
				}
			}
		},
		"no LLM proxy": func(r *llmRenameFixture) {
			r.config.EnvMappings[1].LLMProxy = nil
		},
		"pipeline lookup fails": func(r *llmRenameFixture) {
			r.pipelineFn = func() (*models.DeploymentPipelineResponse, error) { return nil, errors.New("openchoreo unavailable") }
		},
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			r := newLLMRenameFixture(t)
			breakIt(r)

			err := r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"})

			require.Error(t, err)
			require.Zero(t, r.writes, "nothing may be written before every environment resolves")
			require.Zero(t, r.lastTx.commits)
		})
	}
}

// A project with no deployment pipeline has no first environment: the bindings are still
// rewritten, as before.
func TestLLMConfigRename_NoPipelineStillRewritesBindings(t *testing.T) {
	r := newLLMRenameFixture(t)
	r.pipelineFn = func() (*models.DeploymentPipelineResponse, error) { return nil, utils.ErrDeploymentPipelineNotFound }

	require.NoError(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))
	requireVarNames(t, r.bindings["stage"], "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
}

// A failure removing the old names from the Component, the first write, still restores it.
func TestLLMConfigRename_ComponentFailureRollsBack(t *testing.T) {
	r := newLLMRenameFixture(t)
	removeErr := errors.New("component update conflict")
	r.failWrite["component-remove"] = removeErr

	err := r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"})

	require.ErrorIs(t, err, removeErr)
	require.Zero(t, r.lastTx.commits)
	requireVarNames(t, r.bindings["dev"], "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
	requireVarNames(t, r.component, "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
}

// A rename to the names already stored writes nothing, and neither does any rename of an
// external agent's config, which reads its values from AMS.
func TestLLMConfigRename_NothingToRewrite(t *testing.T) {
	t.Run("same names", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		require.NoError(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "OPENAI_URL"}))
		require.Zero(t, r.writes)
		require.Equal(t, 1, r.lastTx.commits)
	})
	t.Run("external agent", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		r.lastTx = &mcpRenameCommitTx{onCommit: func() {}}
		database, err := gorm.Open(postgres.New(postgres.Config{Conn: &mcpRenameCommitPool{tx: r.lastTx}}), &gorm.Config{DisableAutomaticPing: true})
		require.NoError(t, err)
		r.f.svc.db = database
		require.NoError(t, r.f.svc.updateLLMConfigEnvironmentVariableNames(context.Background(), r.config, llmPlacementOU, "proj", "agent",
			r.envNames, externalAgentPolicy, []models.EnvironmentVariableConfig{{Key: "url", Name: "LLM_BASE_URL"}}))
		require.Zero(t, r.writes)
		require.Equal(t, map[string]string{"url": "LLM_BASE_URL"}, r.renamedTo)
	})
}

// An invalid name is refused as invalid input before anything is written.
func TestLLMConfigRename_InvalidNameIsInvalidInput(t *testing.T) {
	r := newLLMRenameFixture(t)

	err := r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "OPENAI_API_KEY"})

	require.ErrorIs(t, err, utils.ErrInvalidInput)
	require.Zero(t, r.writes)
}
