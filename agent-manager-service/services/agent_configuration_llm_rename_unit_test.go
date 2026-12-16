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
	otherRows  []models.AgentEnvConfigVariable
	component  []client.EnvVar
	bindings   map[string][]client.EnvVar
	writes     int
	failWrite  map[string]error
	renamedTo  map[string]string
	lastTx     *mcpRenameCommitTx
	pipelineFn func() (*models.DeploymentPipelineResponse, error)
	// keptEnvs is the request's environments (nil: the request has no EnvMappings).
	keptEnvs map[string]bool
	// commitErr fails the rename's COMMIT; onCommit runs just before it.
	commitErr error
	onCommit  func()
	// poolLookups counts gateway and proxy lookups through the shared pool;
	// lookupsInTx those made while the rename transaction was open.
	poolLookups int
	lookupsInTx int
	inTx        bool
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

	r.onCommit = func() {}
	lookup := func() {
		r.poolLookups++
		if r.inTx {
			r.lookupsInTx++
		}
	}
	f.svc.llmProxyDeploymentService.proxyRepo = &repomocks.LLMProxyRepositoryMock{
		GetByIDFunc: func(handle, _ string) (*models.LLMProxy, error) {
			lookup()
			return proxies[handle], nil
		},
	}
	getGateway := f.gatewayRepo.GetByUUIDFunc
	f.gatewayRepo.GetByUUIDFunc = func(id string) (*models.Gateway, error) {
		lookup()
		return getGateway(id)
	}
	f.svc.envVariableRepo = &repomocks.AgentEnvConfigVariableRepositoryMock{
		LockAndListByAgentFunc: func(context.Context, *gorm.DB, string, string, string) ([]models.AgentEnvConfigVariable, error) {
			r.inTx = true
			return append(append([]models.AgentEnvConfigVariable(nil), r.rows...), r.otherRows...), nil
		},
		ListByConfigForUpdateFunc: func(context.Context, *gorm.DB, uuid.UUID) ([]models.AgentEnvConfigVariable, error) {
			return append([]models.AgentEnvConfigVariable(nil), r.rows...), nil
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
		// The environment's variables as the agent sees them: the binding's own over the base.
		GetComponentConfigurationsFunc: func(_ context.Context, _, _, _, env string) ([]models.EnvVars, error) {
			var out []models.EnvVars
			for _, v := range mergeRenameTestVars(r.component, nil, r.bindings[env]) {
				ev := models.EnvVars{Key: v.Key, Value: v.Value}
				if v.ValueFrom != nil && v.ValueFrom.SecretKeyRef != nil {
					ev.IsSensitive, ev.SecretRef, ev.SecretKey = true, v.ValueFrom.SecretKeyRef.Name, v.ValueFrom.SecretKeyRef.Key
				}
				out = append(out, ev)
			}
			return out, nil
		},
		GetReleaseBindingEnvVarsFunc: func(_ context.Context, _, _, env string) ([]client.EnvVar, error) {
			return append([]client.EnvVar(nil), r.bindings[env]...), nil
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
			return r.failWrite["component-update"]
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
	r.inTx = false
	r.lastTx = &mcpRenameCommitTx{onCommit: func() {
		r.inTx = false
		r.onCommit()
	}, commitErr: r.commitErr}
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &mcpRenameCommitPool{tx: r.lastTx}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	r.f.svc.db = database
	return r.f.svc.updateLLMConfigEnvironmentVariableNames(context.Background(), r.config, llmPlacementOU, "proj", "agent",
		r.envNames, platformAgentPolicy, overrides, r.keptEnvs)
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
			r.envNames, externalAgentPolicy, []models.EnvironmentVariableConfig{{Key: "url", Name: "LLM_BASE_URL"}}, nil))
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

// A COMMIT that fails after the live rewrite used to leave the deployment on the new names
// while the rows kept the old ones; a later, different rename then left the first attempt's
// names behind. The undo plan is now kept until COMMIT, as for MCP configurations.
func TestLLMConfigRename_CommitFailureUndoesLiveRewrite(t *testing.T) {
	t.Run("rows unchanged: the rewrite is undone", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		r.commitErr = errors.New("transaction aborted at commit")

		err := r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"})

		require.ErrorIs(t, err, r.commitErr)
		require.Equal(t, 1, r.lastTx.commits)
		for _, env := range []string{"dev", "stage"} {
			requireVarNames(t, r.bindings[env], "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
			require.Equal(t, "http://"+env+"-gw:8080/"+env+"-proxy", envVarByKey(t, r.bindings[env], "OPENAI_URL").Value)
		}
		requireVarNames(t, r.component, "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
	})
	t.Run("a later rename won the lock: only this attempt's names are removed", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		r.commitErr = errors.New("transaction aborted at commit")
		r.onCommit = func() {
			// The next request renames OPENAI_URL to NEXT_URL from the stored names before
			// this request's recovery takes the lock.
			for i := range r.rows {
				if r.rows[i].VariableKey == "url" {
					r.rows[i].VariableName = "NEXT_URL"
				}
			}
			for env := range r.bindings {
				r.bindings[env] = mergeRenameTestVars(r.bindings[env], []string{"OPENAI_URL"},
					[]client.EnvVar{{Key: "NEXT_URL", Value: "http://" + env + "-gw:8080/" + env + "-proxy"}})
			}
			r.component = mergeRenameTestVars(r.component, []string{"OPENAI_URL"}, []client.EnvVar{{Key: "NEXT_URL", Value: "http://dev-gw:8080/dev-proxy"}})
		}

		err := r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"})

		require.ErrorIs(t, err, r.commitErr)
		for _, env := range []string{"dev", "stage"} {
			requireVarNames(t, r.bindings[env], "NEXT_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
		}
		requireVarNames(t, r.component, "NEXT_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
	})
}

// An environment the same request removes only has to lose the old names; processEnvRemoval
// removes the new ones. Its gateway need not resolve, as before the rename became strict.
func TestLLMConfigRename_RemovedEnvironmentNeedsNoGateway(t *testing.T) {
	breakGateway := func(r *llmRenameFixture, env string) {
		for _, gw := range r.f.placedOn {
			if gw.RuntimeURL == "http://"+env+"-gw:8080" {
				gw.RuntimeURL = ""
			}
		}
	}
	t.Run("removed environment", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		breakGateway(r, "stage")
		r.keptEnvs = map[string]bool{"dev": true}

		require.NoError(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))

		require.Equal(t, 1, r.lastTx.commits)
		requireVarNames(t, r.bindings["dev"], "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
		// Left for the removal step, so it keeps working if the update fails first.
		requireVarNames(t, r.bindings["stage"], "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
		requireVarNames(t, r.component, "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
	})
	t.Run("removed first environment: the Component keeps its own values", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		breakGateway(r, "dev")
		r.keptEnvs = map[string]bool{"stage": true}

		require.NoError(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))

		requireVarNames(t, r.bindings["stage"], "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
		requireVarNames(t, r.component, "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
		require.Equal(t, "http://dev-gw:8080/dev-proxy", envVarByKey(t, r.component, "LLM_BASE_URL").Value)
	})
	t.Run("kept environment still fails", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		breakGateway(r, "stage")
		r.keptEnvs = map[string]bool{"dev": true, "stage": true}

		require.Error(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))
		require.Zero(t, r.writes)
		require.Zero(t, r.lastTx.commits)
	})
}

// The gateway lookups take a connection from the shared pool. Made while the rename
// transaction holds one, they can wait forever on a pool capped at one connection.
func TestLLMConfigRename_LooksUpGatewaysBeforeTheTransaction(t *testing.T) {
	r := newLLMRenameFixture(t)

	require.NoError(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))

	require.NotZero(t, r.poolLookups)
	require.Zero(t, r.lookupsInTx, "no pool lookup may run while the rename transaction is open")
}

// The provider variable is written from a lookup. A transient lookup failure used to drop it
// under its new name while the rename committed, so a retry found nothing to rename.
func TestLLMConfigRename_ProviderLookupFailure(t *testing.T) {
	withProvider := func(r *llmRenameFixture, lookupErr error) {
		providerUUID := uuid.New()
		for i := range r.config.EnvMappings {
			r.config.EnvMappings[i].LLMProxy.Configuration.Provider = providerUUID.String()
		}
		r.f.svc.llmProviderRepo.(*repomocks.LLMProviderRepositoryMock).GetByUUIDFunc = func(string, string) (*models.LLMProvider, error) {
			if lookupErr != nil {
				return nil, lookupErr
			}
			return &models.LLMProvider{UUID: providerUUID, TemplateHandle: "openai"}, nil
		}
	}
	trackProvider := func(r *llmRenameFixture) {
		for _, env := range []string{"dev", "stage"} {
			r.rows = append(r.rows, models.AgentEnvConfigVariable{
				ConfigUUID: r.config.UUID, EnvironmentUUID: r.f.env(env), VariableKey: "provider", VariableName: "OPENAI_PROVIDER",
			})
			r.bindings[env] = append(r.bindings[env], client.EnvVar{Key: "OPENAI_PROVIDER", Value: "openai"})
		}
		r.component = append(r.component, client.EnvVar{Key: "OPENAI_PROVIDER", Value: "openai"})
	}
	transient := errors.New("connection reset")

	t.Run("transient failure fails the rename", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		trackProvider(r)
		withProvider(r, transient)

		err := r.rename(t, models.EnvironmentVariableConfig{Key: "provider", Name: "LLM_PROVIDER"})

		require.ErrorIs(t, err, transient)
		require.Zero(t, r.writes)
		require.Zero(t, r.lastTx.commits)
	})
	t.Run("deleted provider still renames", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		trackProvider(r)
		withProvider(r, gorm.ErrRecordNotFound)

		require.NoError(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))
		requireVarNames(t, r.bindings["stage"], "LLM_BASE_URL", "OPENAI_API_KEY", "OPENAI_PROVIDER", "AGENT_OWN_VAR")
	})
	t.Run("environment without a provider variable ignores the lookup", func(t *testing.T) {
		r := newLLMRenameFixture(t)
		withProvider(r, transient)

		require.NoError(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))
		requireVarNames(t, r.bindings["stage"], "LLM_BASE_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
	})
}

// Rollback puts back what each binding held, not what its gateway would give today: a binding
// still on an earlier gateway URL gets that URL back.
func TestLLMConfigRename_RollbackRestoresEachBindingsOwnValues(t *testing.T) {
	r := newLLMRenameFixture(t)
	const staleURL = "http://previous-dev-gw:8080/dev-proxy"
	r.bindings["dev"] = mergeRenameTestVars(r.bindings["dev"], nil, []client.EnvVar{{Key: "OPENAI_URL", Value: staleURL}})
	r.failWrite["stage"] = errors.New("stage ReleaseBinding update rejected")

	require.Error(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))

	requireVarNames(t, r.bindings["dev"], "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
	require.Equal(t, staleURL, envVarByKey(t, r.bindings["dev"], "OPENAI_URL").Value)
	require.Equal(t, "dev-openai-secret", envVarByKey(t, r.bindings["dev"], "OPENAI_API_KEY").ValueFrom.SecretKeyRef.Name)
}

// A binding that inherits an old name from the base, rather than setting it, must not set it
// after a rollback: an entry of its own would mask later changes to the base value.
func TestLLMConfigRename_RollbackLeavesInheritedNamesInherited(t *testing.T) {
	r := newLLMRenameFixture(t)
	r.bindings["stage"] = mergeRenameTestVars(r.bindings["stage"], []string{"OPENAI_URL"}, nil)
	r.failWrite["stage"] = errors.New("stage ReleaseBinding update rejected")

	require.Error(t, r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: "LLM_BASE_URL"}))

	requireVarNames(t, r.bindings["stage"], "OPENAI_API_KEY", "AGENT_OWN_VAR")
	requireVarNames(t, r.bindings["dev"], "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
	requireVarNames(t, r.component, "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
}

// A name the agent already uses for something else is refused before any write: renaming onto
// it would overwrite it, and undoing a failed rename would delete it.
func TestLLMConfigRename_RefusesNameInUse(t *testing.T) {
	cases := map[string]struct {
		name  string
		setup func(r *llmRenameFixture)
	}{
		"agent variable on the Component": {name: "AGENT_OWN_VAR", setup: func(*llmRenameFixture) {}},
		"variable set only in one environment": {name: "STAGE_ONLY", setup: func(r *llmRenameFixture) {
			r.bindings["stage"] = append(r.bindings["stage"], client.EnvVar{Key: "STAGE_ONLY", Value: "stage"})
		}},
		"name of another configuration": {name: "GITHUB_URL", setup: func(r *llmRenameFixture) {
			r.otherRows = []models.AgentEnvConfigVariable{{ConfigUUID: uuid.New(), EnvironmentUUID: r.f.env("dev"), VariableKey: "url", VariableName: "GITHUB_URL"}}
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := newLLMRenameFixture(t)
			tc.setup(r)
			// The first write fails: compensation must not delete the variable either.
			r.failWrite["component-remove"] = errors.New("component update conflict")

			err := r.rename(t, models.EnvironmentVariableConfig{Key: "url", Name: tc.name})

			require.ErrorIs(t, err, utils.ErrInvalidInput)
			require.Zero(t, r.writes)
			require.Zero(t, r.lastTx.commits)
			requireVarNames(t, r.component, "OPENAI_URL", "OPENAI_API_KEY", "AGENT_OWN_VAR")
		})
	}
}
