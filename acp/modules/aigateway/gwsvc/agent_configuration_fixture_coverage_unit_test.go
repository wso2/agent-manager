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
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"
)

// errStoreDown is what a failing repository or core lookup answers in these tests.
var errStoreDown = errors.New("store unavailable")

// errNoQueries is what the scripted database answers to any read: the code under test only writes through it.
var errNoQueries = errors.New("scripted database answers no queries")

// scriptedDB is a database whose transactions begin and commit, whose writes affect rows rows or fail with execErr,
// and which records each statement written.
type scriptedDB struct {
	gorm.ConnPool
	rows    int64
	execErr error

	mu    sync.Mutex
	execs []string
}

func (p *scriptedDB) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	return &scriptedTx{db: p}, nil
}

func (p *scriptedDB) ExecContext(_ context.Context, query string, _ ...any) (sql.Result, error) {
	return p.exec(query)
}

func (p *scriptedDB) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errNoQueries
}

func (p *scriptedDB) exec(query string) (sql.Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.execs = append(p.execs, query)
	if p.execErr != nil {
		return nil, p.execErr
	}
	return driver.RowsAffected(p.rows), nil
}

func (p *scriptedDB) statements() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.execs...)
}

type scriptedTx struct {
	gorm.ConnPool
	db *scriptedDB
}

func (t *scriptedTx) ExecContext(_ context.Context, query string, _ ...any) (sql.Result, error) {
	return t.db.exec(query)
}

func (t *scriptedTx) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errNoQueries
}

func (*scriptedTx) Commit() error   { return nil }
func (*scriptedTx) Rollback() error { return nil }

// newScriptedDB opens a gorm database over a scriptedDB whose writes affect rows rows.
func newScriptedDB(t *testing.T, rows int64, execErr error) (*gorm.DB, *scriptedDB) {
	t.Helper()
	pool := &scriptedDB{rows: rows, execErr: execErr}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard})
	require.NoError(t, err)
	return db, pool
}

const (
	covOU      = "org-cov"
	covProject = "proj-cov"
	covAgent   = "agent-cov"
)

// configFixture is an agent configuration service wired down to mocked repositories. Each collaborator service is
// the real one, so the paths under test run their real lookups; a repository func left nil panics if reached.
type configFixture struct {
	svc          *agentConfigurationService
	db           *scriptedDB
	configRepo   *gwrepomocks.AgentConfigurationRepositoryMock
	envMapRepo   *gwrepomocks.EnvAgentModelMappingRepositoryMock
	mcpMapRepo   *gwrepomocks.EnvAgentMCPMappingRepositoryMock
	varRepo      *gwrepomocks.AgentEnvConfigVariableRepositoryMock
	proxyRepo    *gwrepomocks.LLMProxyRepositoryMock
	providerRepo *gwrepomocks.LLMProviderRepositoryMock
	mcpProxyRepo *gwrepomocks.MCPProxyRepositoryMock
	gatewayRepo  *gwrepomocks.GatewayRepositoryMock
	deployRepo   *gwrepomocks.DeploymentRepositoryMock
	apiKeyRepo   *gwrepomocks.APIKeyRepositoryMock
	appRepo      *gwrepomocks.AIApplicationRepositoryMock
	core         *gwtest.Core
	envs         []*modkit.Environment
}

func newConfigFixture(t *testing.T) *configFixture {
	t.Helper()
	db, pool := newScriptedDB(t, 1, nil)
	f := &configFixture{
		db:           pool,
		configRepo:   &gwrepomocks.AgentConfigurationRepositoryMock{},
		envMapRepo:   &gwrepomocks.EnvAgentModelMappingRepositoryMock{},
		mcpMapRepo:   &gwrepomocks.EnvAgentMCPMappingRepositoryMock{},
		varRepo:      &gwrepomocks.AgentEnvConfigVariableRepositoryMock{},
		proxyRepo:    &gwrepomocks.LLMProxyRepositoryMock{},
		providerRepo: &gwrepomocks.LLMProviderRepositoryMock{},
		mcpProxyRepo: &gwrepomocks.MCPProxyRepositoryMock{},
		gatewayRepo:  &gwrepomocks.GatewayRepositoryMock{},
		deployRepo:   &gwrepomocks.DeploymentRepositoryMock{},
		apiKeyRepo:   &gwrepomocks.APIKeyRepositoryMock{},
		appRepo:      &gwrepomocks.AIApplicationRepositoryMock{},
		envs:         []*modkit.Environment{{ID: uuid.NewString(), Name: "dev"}},
	}
	f.core = &gwtest.Core{
		ListEnvironmentsFunc: func(context.Context, string) ([]*modkit.Environment, error) { return f.envs, nil },
		GetAgentFunc: func(context.Context, string, string, string) (*modkit.Agent, error) {
			return &modkit.Agent{Provisioning: string(gwutil.ExternalAgent)}, nil
		},
		GetProjectFunc: func(context.Context, string, string) (*modkit.Project, error) {
			return &modkit.Project{ID: uuid.NewString(), Name: covProject}, nil
		},
	}
	// Releasing a proxy's dropped providers also retries the organization's pending revocations and retirements;
	// there are none.
	f.proxyRepo.MarkDroppedProvidersFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.LLMProxyProvider, error) {
		return []gwmodels.LLMProxyProvider{}, nil
	}
	f.proxyRepo.PendingKeyRevocationsFunc = func(context.Context, string) ([]gwmodels.PendingKeyRevocation, error) {
		return []gwmodels.PendingKeyRevocation{}, nil
	}
	f.proxyRepo.RetirementsFunc = func(context.Context, string, time.Time) ([]gwmodels.LLMProxyRetirement, error) {
		return []gwmodels.LLMProxyRetirement{}, nil
	}
	// No gateway is mapped to any environment until a test places one (managedGateway).
	f.gatewayRepo.ListWithFiltersFunc = func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
		return []*gwmodels.Gateway{}, nil
	}
	events := NewGatewayEventsService(&stubEventHub{})
	deployments := &LLMProxyDeploymentService{
		deploymentRepo: f.deployRepo, proxyRepo: f.proxyRepo, providerRepo: f.providerRepo, gatewayRepo: f.gatewayRepo,
	}
	f.svc = &agentConfigurationService{
		db:                        db,
		agentConfigRepo:           f.configRepo,
		envMappingRepo:            f.envMapRepo,
		envMCPMappingRepo:         f.mcpMapRepo,
		envVariableRepo:           f.varRepo,
		llmProviderRepo:           f.providerRepo,
		mcpProxyRepo:              f.mcpProxyRepo,
		gatewayRepo:               f.gatewayRepo,
		llmProxyService:           NewLLMProxyService(f.proxyRepo, f.providerRepo),
		mcpProxyService:           &MCPProxyService{},
		llmProxyDeploymentService: deployments,
		llmProxyAPIKeyService:     NewLLMProxyAPIKeyService(f.proxyRepo, f.gatewayRepo, events, f.apiKeyRepo, f.core),
		apiKeyBroadcaster:         &apiKeyBroadcaster{gatewayRepo: f.gatewayRepo, gatewayService: events, apiKeyRepo: f.apiKeyRepo},
		llmProviderAPIKeyService:  NewLLMProviderAPIKeyService(f.providerRepo, f.gatewayRepo, events, f.apiKeyRepo),
		aiApplicationService:      &AIApplicationService{appRepo: f.appRepo, gatewayRepo: f.gatewayRepo, gatewayService: events, logger: discardLogger()},
		ocClient:                  f.core,
		logger:                    discardLogger(),
	}
	return f
}

// env is the UUID of the fixture's environment name.
func (f *configFixture) env(name string) uuid.UUID {
	for _, e := range f.envs {
		if e.Name == name {
			return uuid.MustParse(e.ID)
		}
	}
	panic("no environment " + name)
}

// managedGateway places every artifact on one managed egress gateway mapped to every environment, and returns it.
func (f *configFixture) managedGateway() *gwmodels.Gateway {
	gw := &gwmodels.Gateway{
		UUID: uuid.New(), Name: "managed", Vhost: "gw.example.com",
		GatewayFunctionalityType: gwmodels.GatewayRoleEgress,
	}
	f.gatewayRepo.ListWithFiltersFunc = func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
		return []*gwmodels.Gateway{gw}, nil
	}
	f.gatewayRepo.EnvironmentMappingExistsFunc = func(string, string) (bool, error) { return true, nil }
	f.gatewayRepo.GetByUUIDFunc = func(string) (*gwmodels.Gateway, error) { return gw, nil }
	f.deployRepo.PlacedGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) {
		return []string{gw.UUID.String()}, nil
	}
	return gw
}

// failDB makes every write to the fixture's database fail with err.
func (f *configFixture) failDB(t *testing.T, err error) {
	t.Helper()
	db, pool := newScriptedDB(t, 1, err)
	f.svc.db, f.db = db, pool
}

// internalAgent makes the core report the agent as hosted by the platform.
func (f *configFixture) internalAgent() {
	f.core.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
		return &modkit.Agent{Provisioning: string(gwutil.InternalAgent)}, nil
	}
}

// storedConfig makes the configuration repository answer cfg for its UUID.
func (f *configFixture) storedConfig(cfg *gwmodels.AgentConfiguration) {
	f.configRepo.GetByUUIDFunc = func(_ context.Context, id uuid.UUID, _ string) (*gwmodels.AgentConfiguration, error) {
		if id == cfg.UUID {
			return cfg, nil
		}
		return nil, gorm.ErrRecordNotFound
	}
}

// llmConfig is an LLM configuration of the fixture's agent.
func llmConfig() *gwmodels.AgentConfiguration {
	return &gwmodels.AgentConfiguration{
		UUID: uuid.New(), Name: "cfg", AgentID: covAgent, ProjectName: covProject, OUID: covOU,
		TypeID: gwmodels.AgentConfigTypeIDLLM,
	}
}

// mcpConfig is an MCP configuration of the fixture's agent.
func mcpConfig() *gwmodels.AgentConfiguration {
	cfg := llmConfig()
	cfg.TypeID = gwmodels.AgentConfigTypeIDMCP
	return cfg
}
