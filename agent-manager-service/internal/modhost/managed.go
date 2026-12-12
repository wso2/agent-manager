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

package modhost

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ManagedWriter applies the managed-resource rules (internal/managed.Service). Apply and Release run in the
// transaction they are given.
type ManagedWriter interface {
	Kinds() []string
	Apply(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, module, kind string, spec any, revision int64, label string) (modkit.ApplyResult, error)
	Release(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, module, kind, handle string) error
	List(ctx context.Context, orgID uuid.UUID, module, kind string) ([]modkit.ManagedRow, error)
}

var (
	errManagedNoOrg  = errors.New("modkit: Managed().Do needs the organization in the context (modkit.WithOrgID)")
	errManagedInHook = errors.New("modkit: Managed().Do cannot run inside a delete hook")
	errUnitEnded     = errors.New("modkit: the unit of work has ended")
)

// checkManaged refuses a managed kind the core does not serve. A host with no writer (a CLI host) checks nothing:
// no module writes there.
func checkManaged(mf modkit.Manifest, w ManagedWriter) error {
	if w == nil {
		return nil
	}
	for _, kind := range mf.Manages {
		if !slices.Contains(w.Kinds(), kind) {
			return fmt.Errorf("manages %q, which the core does not offer (it offers %v)", kind, w.Kinds())
		}
	}
	return nil
}

// managed returns the module's bound managed resources, or the unimplemented ones without a writer.
func (r *runtime) managed(d Deps) modkit.ManagedResources {
	if d.Managed == nil || d.Core == nil {
		return modkit.UnimplementedManaged{}
	}
	return managedResources{
		db: r.h.db, driver: r.h.driver, module: r.name, manages: r.mf.Manages, writer: d.Managed, core: d.Core,
	}
}

// managedResources is modkit.ManagedResources bound to one module.
type managedResources struct {
	db      *gorm.DB
	driver  string
	module  string
	manages []string
	writer  ManagedWriter
	core    modkit.CoreAPI
}

func (m managedResources) declared(kind string) error {
	if !slices.Contains(m.manages, kind) {
		return fmt.Errorf("%w: %s", modkit.ErrManagedUndeclared, kind)
	}
	return nil
}

func (m managedResources) Do(ctx context.Context, fn func(ctx context.Context, u modkit.ManagedTx) error) error {
	ou := modkit.OrgID(ctx)
	if ou == "" {
		return errManagedNoOrg
	}
	if _, ok := hookTx(ctx); ok {
		return errManagedInHook
	}
	orgID, err := uuid.Parse(ou)
	if err != nil {
		return fmt.Errorf("modkit: Managed().Do: organization %q: %w", ou, err)
	}
	if _, err := m.core.EnsureOrg(ctx, ou); err != nil {
		return err
	}
	var done []managedRecord
	err = dbx.RetryTx(ctx, m.db, func(tx *gorm.DB) error {
		u := &managedTx{m: m, orgID: orgID}
		err := u.run(ctx, tx, fn)
		done = u.records
		return err
	})
	if err != nil {
		return err
	}
	// Recorded only once the unit committed, so no record describes a write that was rolled back.
	for _, r := range done {
		r.emit(ctx, ou, m.module)
	}
	return nil
}

func (m managedResources) List(ctx context.Context, kind string) ([]modkit.ManagedRow, error) {
	if err := m.declared(kind); err != nil {
		return nil, err
	}
	orgID, err := uuid.Parse(modkit.OrgID(ctx))
	if err != nil {
		return nil, errManagedNoOrg
	}
	return m.writer.List(ctx, orgID, m.module, kind)
}

// managedTx is one unit of work: fn's view of the transaction.
type managedTx struct {
	m       managedResources
	orgID   uuid.UUID
	ctx     context.Context // for the core's statements: never cancelled mid-statement on PostgreSQL
	tx      *gorm.DB        // the unit's transaction behind the guard
	mu      sync.Mutex
	ended   bool
	records []managedRecord
}

// run runs fn as a delete hook runs: with a deadline, behind a guard that refuses statements once it returns or
// runs out of time, and recovering a panic.
func (u *managedTx) run(ctx context.Context, tx *gorm.DB, fn func(context.Context, modkit.ManagedTx) error) error {
	deadline := time.Now().Add(modkit.HookTimeout)
	fctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	core := tx.WithContext(context.WithoutCancel(ctx))
	u.ctx = fctx
	if u.m.driver == "postgres" {
		// A cancelled statement closes a PostgreSQL connection, and with it the transaction, so the server's
		// statement_timeout bounds the unit's statements instead.
		ms := max(time.Until(deadline).Milliseconds(), 1)
		if err := core.Exec(fmt.Sprintf("SET LOCAL statement_timeout = %d", ms)).Error; err != nil {
			return fmt.Errorf("modkit: bounding the unit's statements: %w", err)
		}
		u.ctx = context.WithoutCancel(fctx)
	}
	conn := &guardedConn{inner: core.Statement.ConnPool}
	u.tx = guard(core.WithContext(u.ctx), conn)

	done := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- fmt.Errorf("panic: %v", p)
			}
		}()
		done <- fn(fctx, u)
	}()
	var err error
	select {
	case err = <-done:
	case <-fctx.Done():
		err = fmt.Errorf("the unit of work did not finish in time: %w", fctx.Err())
	}
	u.mu.Lock()
	u.ended = true
	u.mu.Unlock()
	conn.close()
	if err == nil && u.m.driver == "postgres" {
		err = core.Exec("SET LOCAL statement_timeout TO DEFAULT").Error
	}
	if err != nil {
		return fmt.Errorf("module %s: %w", u.m.module, err)
	}
	return nil
}

func (u *managedTx) Tx() *gorm.DB { return u.tx }

// inSavepoint runs write in a savepoint of the unit, so an error leaves nothing of it and the unit usable.
func (u *managedTx) inSavepoint(kind string, write func(sp *gorm.DB) error) error {
	if err := u.m.declared(kind); err != nil {
		return err
	}
	u.mu.Lock()
	ended := u.ended
	u.mu.Unlock()
	if ended {
		return errUnitEnded
	}
	return u.tx.Transaction(write)
}

func (u *managedTx) Apply(kind string, spec any, revision int64, label string) (modkit.ApplyResult, error) {
	var res modkit.ApplyResult
	err := u.inSavepoint(kind, func(sp *gorm.DB) error {
		var err error
		res, err = u.m.writer.Apply(u.ctx, sp, u.orgID, u.m.module, kind, spec, revision, label)
		return err
	})
	if err != nil {
		return modkit.ApplyResult{}, err
	}
	if res.Outcome != modkit.OutcomeStale {
		u.add(managedRecord{action: writeAction(kind, res.Outcome), kind: kind, id: res.ID, label: label})
	}
	return res, nil
}

func (u *managedTx) Release(kind, handle string) error {
	err := u.inSavepoint(kind, func(sp *gorm.DB) error {
		return u.m.writer.Release(u.ctx, sp, u.orgID, u.m.module, kind, handle)
	})
	if err == nil {
		u.add(managedRecord{action: audit.ActionManagedResourceRelease, kind: kind, name: handle})
	}
	return err
}

func (u *managedTx) add(r managedRecord) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.records = append(u.records, r)
}

// managedRecord is an audit record a unit writes once it commits.
type managedRecord struct {
	action      audit.Action
	kind, id    string
	name, label string
}

// managedAudit is the audit resource and the create and update actions of each kind.
var managedAudit = map[string]struct {
	resource       string
	create, update audit.Action
}{
	models.ManagedKindLLMProviderTemplate: {audit.ResourceLLMProviderTemplate, audit.ActionLLMProviderTemplateCreate, audit.ActionLLMProviderTemplateUpdate},
	models.ManagedKindLLMProvider:         {audit.ResourceLLMProvider, audit.ActionLLMProviderCreate, audit.ActionLLMProviderUpdate},
	models.ManagedKindMCPServer:           {audit.ResourceMCPServer, audit.ActionMCPServerCreate, audit.ActionMCPServerUpdate},
}

func writeAction(kind string, outcome modkit.ApplyOutcome) audit.Action {
	if outcome == modkit.OutcomeCreated {
		return managedAudit[kind].create
	}
	return managedAudit[kind].update
}

// emit writes the record with the request's actor, naming the module. It is an ancillary record, so the route's
// own record of the request is kept.
func (r managedRecord) emit(ctx context.Context, ou, module string) {
	opts := []audit.Option{audit.Org(ou), audit.ResourceNamed(managedAudit[r.kind].resource, r.id, r.name), audit.Detail("module", module)}
	if r.action == audit.ActionManagedResourceRelease {
		opts = append(opts, audit.Detail("kind", r.kind))
	} else {
		opts = append(opts, audit.Detail("managed", true), audit.Detail("sourceLabel", r.label))
	}
	audit.RecordAncillary(ctx, r.action, opts...)
}
