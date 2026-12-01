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

package gwsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// unreadableImports is a GatewayImports whose records can't be read.
func unreadableImports() *GatewayImports {
	return NewGatewayImports(nil, &gwrepomocks.GatewayImportRepositoryMock{
		GetByArtifactFunc: func(context.Context, string, uuid.UUID) (*gwmodels.GatewayImport, error) {
			return nil, errStoreDown
		},
		ListByArtifactsFunc: func(context.Context, string, []uuid.UUID) (map[uuid.UUID]gwmodels.GatewayImport, error) {
			return nil, errStoreDown
		},
	}, nil, nil)
}

// A provider is not shown, and not deleted, when the record of where it was created can't be read: the origin
// would be wrong, and a gateway's provider would be deleted as AMP's own.
func TestLLMProviderFailsWhenItsImportRecordCannotBeRead(t *testing.T) {
	provider := &gwmodels.LLMProvider{UUID: uuid.New(), Configuration: gwmodels.LLMProviderConfig{Handle: "p1"}}
	repo := &gwrepomocks.LLMProviderRepositoryMock{
		ListFunc:      func(string, int, int) ([]*gwmodels.LLMProvider, error) { return []*gwmodels.LLMProvider{provider}, nil },
		GetByUUIDFunc: func(string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
	}
	svc := NewLLMProviderService(nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, unreadableImports())
	ctx, id := context.Background(), provider.UUID.String()

	for name, call := range map[string]func() error{
		"list": func() error { _, _, err := svc.List("org", 10, 0); return err },
		"get":  func() error { _, err := svc.Get(id, "org"); return err },
		"fill origin": func() error {
			return svc.FillOrigin(ctx, "org", &gwmodels.LLMProvider{UUID: provider.UUID})
		},
		"delete": func() error { return svc.Delete(ctx, id, "org", nil) },
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, call(), errStoreDown)
		})
	}
}

// The same holds for an organization template: no read, update or delete goes through without its record.
func TestLLMProviderTemplateFailsWhenItsImportRecordCannotBeRead(t *testing.T) {
	tpl := &gwmodels.LLMProviderTemplate{UUID: uuid.New(), Handle: "acme-llm", Name: "Acme"}
	repo := &gwrepomocks.LLMProviderTemplateRepositoryMock{
		ListFunc: func(string, int, int) ([]*gwmodels.LLMProviderTemplate, error) {
			return []*gwmodels.LLMProviderTemplate{tpl}, nil
		},
		GetByHandleFunc: func(string, string) (*gwmodels.LLMProviderTemplate, error) { return tpl, nil },
	}
	svc := NewLLMProviderTemplateService(repo, NewLLMTemplateStore(), unreadableImports())

	for name, call := range map[string]func() error{
		"list":        func() error { _, _, err := svc.List("org", 10, 0); return err },
		"get":         func() error { _, err := svc.Get("org", "acme-llm"); return err },
		"fill origin": func() error { return svc.FillOrigin("org", &gwmodels.LLMProviderTemplate{UUID: tpl.UUID}) },
		"update": func() error {
			_, err := svc.Update("org", "acme-llm", &gwmodels.LLMProviderTemplate{Name: "Acme 2"})
			return err
		},
		"delete": func() error { return svc.Delete("org", "acme-llm") },
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, call(), errStoreDown)
		})
	}

	// A template that can't be read for the check fails the write the same way.
	repo.GetByHandleFunc = func(string, string) (*gwmodels.LLMProviderTemplate, error) { return nil, errStoreDown }
	_, err := svc.Update("org", "acme-llm", &gwmodels.LLMProviderTemplate{Name: "Acme 2"})
	assert.ErrorIs(t, err, errStoreDown)
	assert.ErrorIs(t, svc.Delete("org", "acme-llm"), errStoreDown)
	assert.Empty(t, repo.UpdateCalls())
	assert.Empty(t, repo.DeleteCalls())
}

// And for a proxy: no read, runtime update or delete goes through without its record.
func TestLLMProxyFailsWhenItsImportRecordCannotBeRead(t *testing.T) {
	proxy := &gwmodels.LLMProxy{UUID: uuid.New(), ProjectUUID: uuid.New()}
	provider := &gwmodels.LLMProvider{UUID: uuid.New()}
	repo := &gwrepomocks.LLMProxyRepositoryMock{
		ListFunc:            func(string, int, int) ([]*gwmodels.LLMProxy, error) { return []*gwmodels.LLMProxy{proxy}, nil },
		CountFunc:           func(string) (int, error) { return 1, nil },
		ListByProviderFunc:  func(string, string, int, int) ([]*gwmodels.LLMProxy, error) { return []*gwmodels.LLMProxy{proxy}, nil },
		CountByProviderFunc: func(string, string) (int, error) { return 1, nil },
		GetByIDFunc:         func(string, string) (*gwmodels.LLMProxy, error) { return proxy, nil },
		GetByIDCtxFunc:      func(context.Context, string, string) (*gwmodels.LLMProxy, error) { return proxy, nil },
	}
	providers := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
	}
	svc := NewLLMProxyService(repo, providers, unreadableImports())
	ctx, project := context.Background(), proxy.ProjectUUID.String()
	moved := "/moved"

	for name, call := range map[string]func() error{
		"list":             func() error { _, _, err := svc.List("org", nil, 10, 0); return err },
		"list by provider": func() error { _, _, err := svc.ListByProvider("org", provider.UUID.String(), 10, 0); return err },
		"get":              func() error { _, err := svc.Get("x1", "org"); return err },
		"fill origin":      func() error { return svc.FillOrigin("org", &gwmodels.LLMProxy{UUID: proxy.UUID}) },
		"update": func() error {
			_, err := svc.Update("x1", "org", &gwmodels.LLMProxy{Configuration: gwmodels.LLMProxyConfig{Context: &moved}})
			return err
		},
		"delete": func() error { return svc.DeleteInProject(ctx, "x1", "org", project, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, call(), errStoreDown)
		})
	}
	assert.Empty(t, repo.UpdateCalls())
}

// And for an MCP proxy: no read, update or delete goes through without its record.
func TestMCPProxyFailsWhenItsImportRecordCannotBeRead(t *testing.T) {
	proxy := &gwmodels.MCPProxy{UUID: uuid.New(), Handle: "github-tools", Name: "GitHub Tools", Version: "v1.0"}
	repo := &gwrepomocks.MCPProxyRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return proxy, nil },
		ListFunc: func(context.Context, string, gwrepo.MCPProxyListFilter) ([]*gwmodels.MCPProxy, int64, error) {
			return []*gwmodels.MCPProxy{proxy}, 1, nil
		},
	}
	svc := &MCPProxyService{repo: repo, imports: unreadableImports(), logger: discardLogger()}
	ctx := context.Background()

	for name, call := range map[string]func() error{
		"list":   func() error { _, err := svc.List(ctx, "org", nil, 10, 0); return err },
		"get":    func() error { _, err := svc.Get(ctx, "org", "github-tools"); return err },
		"delete": func() error { return svc.Delete(ctx, "org", "github-tools") },
		"update": func() error {
			_, err := svc.Update(ctx, "org", "github-tools", &gwmodels.MCPProxyDTO{Name: "GitHub Tools", Version: "v1.0"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, call(), errStoreDown)
		})
	}
}

// On an MCP proxy a gateway created, an update that keeps the runtime saves only the description. A proxy deleted
// meanwhile is reported as not found, and a store that fails fails the update.
func TestMCPProxyImportedDescriptionUpdateFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		lock, reread error // GetByHandleForUpdate's and the final GetByHandle's errors
		save         error
		want         error
	}{
		"deleted before the save": {lock: gorm.ErrRecordNotFound, want: gwerr.ErrMCPProxyNotFound},
		"lock fails":              {lock: errStoreDown, want: errStoreDown},
		"save fails":              {save: errStoreDown, want: errStoreDown},
		"deleted after the save":  {reread: gorm.ErrRecordNotFound, want: gwerr.ErrMCPProxyNotFound},
		"read back fails":         {reread: errStoreDown, want: errStoreDown},
	} {
		t.Run(name, func(t *testing.T) {
			gw := &gwmodels.Gateway{UUID: uuid.New(), OUID: "org", Name: "edge"}
			proxy := &gwmodels.MCPProxy{
				UUID: uuid.New(), Handle: "github-tools",
				Configuration: gwmodels.MCPProxyConfig{Name: "GitHub Tools", Version: "v1.0"},
			}
			imports := NewGatewayImports(nil, &gwrepomocks.GatewayImportRepositoryMock{
				GetByArtifactFunc: func(_ context.Context, ouID string, id uuid.UUID) (*gwmodels.GatewayImport, error) {
					return &gwmodels.GatewayImport{OrgID: ouID, TargetID: id, GatewayID: gw.UUID}, nil
				},
			}, &gwrepomocks.GatewayRepositoryMock{
				GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return gw, nil },
			}, nil)
			reads := 0
			repo := &gwrepomocks.MCPProxyRepositoryMock{
				GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) {
					if reads++; reads > 1 && tc.reread != nil {
						return nil, tc.reread
					}
					return proxy, nil
				},
				GetByHandleForUpdateFunc: func(context.Context, *gorm.DB, string, string) (*gwmodels.MCPProxy, error) {
					if tc.lock != nil {
						return nil, tc.lock
					}
					return proxy, nil
				},
				UpdateFunc: func(context.Context, *gorm.DB, *gwmodels.MCPProxy, string) error { return tc.save },
			}
			database, err := gorm.Open(postgres.New(postgres.Config{Conn: &noopTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
			require.NoError(t, err)
			svc := &MCPProxyService{db: database, repo: repo, imports: imports, logger: discardLogger()}
			description := "served by the gateway"

			_, err = svc.Update(context.Background(), "org", "github-tools", &gwmodels.MCPProxyDTO{
				Name: "GitHub Tools", Version: "v1.0", Description: &description,
			})

			require.ErrorIs(t, err, tc.want)
		})
	}
}

// A provider a gateway created is forgotten only once nothing uses it: one a proxy still uses stays, a failed check
// stops the delete, and a provider deleted meanwhile is reported as not found.
func TestLLMProviderForgetKeepsAProviderInUse(t *testing.T) {
	for name, tc := range map[string]struct {
		hasProxies bool
		checkErr   error
		deleteErr  error
		want       error
	}{
		"used by a proxy":   {hasProxies: true, want: gwerr.ErrLLMProviderHasProxies},
		"proxy check fails": {checkErr: errStoreDown, want: errStoreDown},
		"deleted meanwhile": {deleteErr: gorm.ErrRecordNotFound, want: gwerr.ErrLLMProviderNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			provider := &gwmodels.LLMProvider{UUID: uuid.New(), Configuration: gwmodels.LLMProviderConfig{Handle: "p1"}}
			repo := &gwrepomocks.LLMProviderRepositoryMock{
				GetByUUIDFunc:            func(string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
				HasAssociatedProxiesFunc: func(context.Context, uuid.UUID) (bool, error) { return tc.hasProxies, tc.checkErr },
				DeleteTxFunc:             func(context.Context, *gorm.DB, string, string) error { return tc.deleteErr },
			}
			repo.WithTxFunc = func(*gorm.DB) gwrepo.LLMProviderRepository { return repo }
			records := &gwrepomocks.GatewayImportRepositoryMock{ // DeleteFunc unset: the record must stay
				GetByArtifactFunc: func(_ context.Context, ouID string, id uuid.UUID) (*gwmodels.GatewayImport, error) {
					return &gwmodels.GatewayImport{OrgID: ouID, TargetID: id, DeployedArtifactID: &id, GatewayID: uuid.New()}, nil
				},
			}
			records.WithTxFunc = func(*gorm.DB) gwrepo.GatewayImportRepository { return records }
			deployments := &gwrepomocks.DeploymentRepositoryMock{
				LockStatusRowsFunc: func(context.Context, *gorm.DB, string, []uuid.UUID) error { return nil },
				StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
					return []gwmodels.DeploymentStatusRecord{}, nil
				},
			}
			deployments.WithTxFunc = func(*gorm.DB) gwrepo.DeploymentRepository { return deployments }
			database, err := gorm.Open(postgres.New(postgres.Config{Conn: &noopTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
			require.NoError(t, err)
			svc := NewLLMProviderService(nil, repo, nil, nil, nil, nil, nil, nil, nil, nil,
				NewGatewayImports(database, records, nil, deployments))

			err = svc.Delete(context.Background(), provider.UUID.String(), "org", nil)

			require.ErrorIs(t, err, tc.want)
			if tc.hasProxies || tc.checkErr != nil {
				assert.Empty(t, repo.DeleteTxCalls())
			}
		})
	}
}
