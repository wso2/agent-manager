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

// The fakes the service tests share. On main the service encrypted a
// connection's credential into a column and wrote audit events itself; here
// the credential is in the module's secrets and the route writes the audit
// record, so these stand in for the module's secrets, the request's audit
// record and the core's agents.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories/repomocks"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeSecrets is an in-memory modkit.Secrets keyed by organization and path.
// In(tx) returns the same store: the tests check what is stored, not the
// transaction it was stored in.
type fakeSecrets struct {
	mu     sync.Mutex
	values map[string]string
}

var _ modkit.Secrets = (*fakeSecrets)(nil)

// testSecrets is the store of every service the tests make. Connection IDs
// are random, so the tests never see each other's secrets.
var testSecrets = &fakeSecrets{values: map[string]string{}}

func (*fakeSecrets) Prepare(ctx context.Context, _, _, _ string) (context.Context, error) {
	return ctx, nil
}

func (s *fakeSecrets) Put(_ context.Context, orgID, path, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[orgID+"|"+path] = value
	return nil
}

func (s *fakeSecrets) Get(_ context.Context, orgID, path string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.values[orgID+"|"+path]
	if !ok {
		return "", modkit.ErrNotFound
	}
	return v, nil
}

func (s *fakeSecrets) Delete(_ context.Context, orgID, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, orgID+"|"+path)
	return nil
}

func (s *fakeSecrets) In(*gorm.DB) modkit.Secrets { return s }

// putStoredSecret stores secret as c's credential, as an earlier save did.
func putStoredSecret(c *models.ShadowConnection, secret any) error {
	raw, err := json.Marshal(secret)
	if err != nil {
		return err
	}
	return testSecrets.Put(context.Background(), c.OrgID, shadowSecretPath(c.ID), string(raw))
}

// rawStoredSecret is the JSON stored as c's credential, or "" when none is.
func rawStoredSecret(c *models.ShadowConnection) string {
	v, _ := testSecrets.Get(context.Background(), c.OrgID, shadowSecretPath(c.ID))
	return v
}

// storedSecret is c's stored credential.
func storedSecret(c *models.ShadowConnection) (models.ShadowConnectionSecret, error) {
	var secret models.ShadowConnectionSecret
	raw, err := testSecrets.Get(context.Background(), c.OrgID, shadowSecretPath(c.ID))
	if err != nil {
		return secret, err
	}
	err = json.Unmarshal([]byte(raw), &secret)
	return secret, err
}

// hasStoredSecret reports whether a credential is stored for c.
func hasStoredSecret(c *models.ShadowConnection) bool { return rawStoredSecret(c) != "" }

// runStep runs the step a repository call is given in its transaction, as the
// repository does; the fakes need no transaction.
func runStep(also repositories.TxStep) error {
	if also == nil {
		return nil
	}
	return also(nil)
}

// shadowDetailRecorder is the audit record of one request: it keeps the
// details and resource the service adds to it.
type shadowDetailRecorder struct {
	mu       sync.Mutex
	details  []map[string]any
	resource [3]string
}

var _ modkit.AuditScope = (*shadowDetailRecorder)(nil)

func (r *shadowDetailRecorder) AuditDetail(key string, value any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.details) == 0 {
		r.details = []map[string]any{{}}
	}
	r.details[0][key] = value
}

func (r *shadowDetailRecorder) AuditResource(kind, id, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resource = [3]string{kind, id, name}
}

func (*shadowDetailRecorder) AuditEnvironment(string)                                    {}
func (*shadowDetailRecorder) AuditProject(string)                                        {}
func (*shadowDetailRecorder) AuditInternalCaller(context.Context, modkit.InternalCaller) {}

// auditableCtx is the context of a request whose audit record is kept.
func auditableCtx(t interface{ Helper() }) context.Context {
	t.Helper()
	return modkit.WithAuditScope(context.Background(), &shadowDetailRecorder{})
}

// fakeAgents is the core's agents: agent name to project. Like the core, it
// finds an agent only in its own project.
type fakeAgents map[string]string

// fakeAgentID is the ID of the agent named name.
func fakeAgentID(name string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(name)).String()
}

func (f fakeAgents) GetAgentByName(_ context.Context, orgID, projectName, name string) (modkit.Agent, error) {
	project, ok := f[name]
	if !ok || project != projectName {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	return modkit.Agent{ID: fakeAgentID(name), OrgID: orgID, ProjectName: project, Name: name}, nil
}

func (f fakeAgents) GetAgent(ctx context.Context, orgID, agentID string) (modkit.Agent, error) {
	for name, project := range f {
		if fakeAgentID(name) == agentID {
			return f.GetAgentByName(ctx, orgID, project, name)
		}
	}
	return modkit.Agent{}, modkit.ErrNotFound
}

func (f fakeAgents) LockAgent(ctx context.Context, _ *gorm.DB, orgID, agentID string) (modkit.Agent, error) {
	for name, project := range f {
		if fakeAgentID(name) == agentID {
			return f.GetAgentByName(ctx, orgID, project, name)
		}
	}
	return modkit.Agent{}, modkit.ErrNotFound
}

func newShadowSvc(repo *repomocks.ShadowAgentRepositoryMock) *shadowAgentService {
	return NewShadowAgentService(repo, ShadowConnectors{}, fakeAgents{"support-agent": "default"},
		testSecrets, false, "scanner:test", discardLogger()).(*shadowAgentService)
}

// newShadowSvcAllowingPrivate is newShadowSvc with the module setting
// allow_private_endpoints on.
func newShadowSvcAllowingPrivate(repo *repomocks.ShadowAgentRepositoryMock) *shadowAgentService {
	return NewShadowAgentService(repo, ShadowConnectors{}, fakeAgents{"support-agent": "default"},
		testSecrets, true, "scanner:test", discardLogger()).(*shadowAgentService)
}

// storedShadowConnection is a mock repository holding one connection whose
// updates are kept, so each update starts from the last one stored.
func storedShadowConnection(t interface{ Helper() }, c models.ShadowConnection, secret models.ShadowConnectionSecret) (
	*repomocks.ShadowAgentRepositoryMock, *models.ShadowConnection,
) {
	t.Helper()
	c.OrgID = shadowTestOU
	stored := &c
	if err := putStoredSecret(stored, secret); err != nil {
		panic(err)
	}
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetConnectionFunc: func(context.Context, string, uuid.UUID) (*models.ShadowConnection, error) {
			cp := *stored
			return &cp, nil
		},
		UpdateConnectionFunc: func(_ context.Context, u *models.ShadowConnection, also repositories.TxStep) error {
			if err := runStep(also); err != nil {
				return err
			}
			*stored = *u
			return nil
		},
	}
	return repo, stored
}
