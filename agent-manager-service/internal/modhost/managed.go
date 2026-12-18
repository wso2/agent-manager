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
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// ManagedWriter applies the managed-resource rules (internal/managed.Service). Apply and Detach run in the
// transaction they are given.
type ManagedWriter interface {
	Kinds() []string
	Apply(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, module, kind string, spec any, revision int64, label string) (modkit.ApplyResult, error)
	Detach(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, module, kind, handle string) error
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
	err = repositories.WithCredentialStaging(ctx, m.db, func(ctx context.Context, tx *gorm.DB) error {
		u := &managedTx{m: m, orgID: orgID}
		if err := u.run(ctx, tx, fn); err != nil {
			return err
		}
		done = u.committed()
		return nil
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
	m        managedResources
	orgID    uuid.UUID
	ctx      context.Context // for the core's statements: never cancelled mid-statement on PostgreSQL
	tx       *gorm.DB        // the unit's transaction behind the guard, for the module: nested transactions refused
	core     *gorm.DB        // the same, for the core's writes, which use savepoints of their own
	ctl      *gorm.DB        // the same, never cancelled: savepoints must roll back even after the deadline
	deadline time.Time       // when the unit's time runs out
	mu       sync.Mutex
	ended    bool
	records  []managedRecord
	// broken is a call whose savepoint could not be rolled back: its writes may remain, so the unit must not
	// commit. retry is a lock conflict or pending credential stage, which re-runs the unit even if fn swallowed it.
	broken, retry error
	// nested is set when the module tried to open a nested transaction: the unit fails, whatever the database
	// driver did with the refused savepoint (PostgreSQL's dialect drops the error).
	nested bool
}

// committed is the unit's audit records, once fn has returned.
func (u *managedTx) committed() []managedRecord {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]managedRecord(nil), u.records...)
}

// run runs fn as a delete hook runs: with a deadline, behind a guard that refuses statements once it returns or
// runs out of time, and recovering a panic.
func (u *managedTx) run(ctx context.Context, tx *gorm.DB, fn func(context.Context, modkit.ManagedTx) error) error {
	fctx, cancel := context.WithDeadline(ctx, time.Now().Add(modkit.HookTimeout))
	defer cancel()
	deadline, _ := fctx.Deadline() // the caller's own deadline, when it is sooner

	core := tx.WithContext(context.WithoutCancel(ctx))
	u.ctx = fctx
	// A cancelled statement closes a PostgreSQL connection, and with it the transaction, so there the server's
	// statement_timeout bounds the unit's statements instead (dbx.BoundStatements).
	cancelStatements, err := dbx.BoundStatements(core, deadline)
	if err != nil {
		return fmt.Errorf("modkit: bounding the unit's statements: %w", err)
	}
	if !cancelStatements {
		u.ctx = context.WithoutCancel(fctx)
	}
	conn := &guardedConn{inner: core.Statement.ConnPool}
	u.core = guard(core.WithContext(u.ctx), conn)
	u.ctl = guard(core, conn)
	u.deadline = deadline
	// The module's handle refuses savepoints, so a nested transaction of its own cannot roll back a managed
	// write whose audit record would then still be written.
	u.tx = u.core.Session(&gorm.Session{NewDB: true, Context: u.ctx})
	u.tx.Statement.ConnPool = noSavepoints{guardedConn: conn, unit: u}

	done := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- fmt.Errorf("panic: %v", p)
			}
		}()
		done <- fn(fctx, u)
	}()
	select {
	case err = <-done:
	case <-fctx.Done():
		err = fmt.Errorf("the unit of work did not finish in time: %w", fctx.Err())
	}
	u.mu.Lock()
	u.ended = true
	u.mu.Unlock()
	conn.close()
	u.mu.Lock()
	switch {
	case u.nested:
		err = errNestedInUnit
	case u.broken != nil:
		err = u.broken
	case err == nil:
		// A swallowed retryable error still requires rolling back the unit.
		err = u.retry
	}
	u.mu.Unlock()
	// Cleared whatever the unit did, unless the database ended the transaction: on SQL Server the limit outlives a
	// rollback to a savepoint.
	if ubErr := dbx.UnboundStatements(core); ubErr != nil && err == nil {
		err = ubErr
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
	// The statement limit is the time the unit has left, not what it had when it began.
	if _, err := dbx.BoundStatements(u.ctl, u.deadline); err != nil {
		return u.fail(err)
	}
	sp := fmt.Sprintf("managed_%d", savepoints.Add(1))
	if err := u.ctl.SavePoint(sp).Error; err != nil {
		return u.fail(err)
	}
	if err := write(u.core); err != nil {
		// A transaction the database ended has nothing left to undo: the unit fails with the error that ended it,
		// and runs again when that was a lock conflict.
		if rbErr := dbx.RollbackToSavepoint(u.ctl, sp); rbErr != nil && !errors.Is(rbErr, dbx.ErrTxEnded) {
			u.mu.Lock()
			u.broken = fmt.Errorf("modkit: undoing a failed managed write: %w (after %s)", rbErr, err.Error())
			u.mu.Unlock()
		}
		return u.fail(err)
	}
	return nil
}

// fail records retryable failures so a callback cannot accidentally commit after swallowing one.
func (u *managedTx) fail(err error) error {
	if dbx.Retryable(err) || repositories.NeedsCredentialStaging(err) {
		u.mu.Lock()
		u.retry = err
		u.mu.Unlock()
	}
	return err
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

func (u *managedTx) Detach(kind, handle string) error {
	err := u.inSavepoint(kind, func(sp *gorm.DB) error {
		return u.m.writer.Detach(u.ctx, sp, u.orgID, u.m.module, kind, handle)
	})
	if err == nil {
		u.add(managedRecord{action: audit.ActionManagedResourceDetach, kind: kind, name: handle})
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
	models.ManagedKindModelEndpoint:       {audit.ResourceModelEndpoint, audit.ActionModelEndpointCreate, audit.ActionModelEndpointUpdate},
	models.ManagedKindModel:               {audit.ResourceModel, audit.ActionModelCreate, audit.ActionModelUpdate},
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
	if r.action == audit.ActionManagedResourceDetach {
		opts = append(opts, audit.Detail("kind", r.kind))
	} else {
		opts = append(opts, audit.Detail("managed", true), audit.Detail("sourceLabel", r.label))
	}
	audit.RecordAncillary(ctx, r.action, opts...)
}

// errNestedInUnit is a module opening a transaction of its own inside a unit of work.
var errNestedInUnit = errors.New("modkit: a unit of work cannot hold a nested transaction; write through u.Tx() directly")

// noSavepoints is the module's view of a unit's connection: savepoints, which nested transactions are made of, are
// refused, so a module cannot roll back part of the unit.
type noSavepoints struct {
	*guardedConn
	unit *managedTx
}

func (n noSavepoints) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	q := strings.ToUpper(strings.TrimSpace(query))
	if strings.HasPrefix(q, "SAVEPOINT") || strings.HasPrefix(q, "ROLLBACK TO") || strings.HasPrefix(q, "RELEASE") ||
		strings.HasPrefix(q, "SAVE TRAN") || strings.HasPrefix(q, "ROLLBACK TRAN") {
		n.unit.mu.Lock()
		n.unit.nested = true
		n.unit.mu.Unlock()
		return nil, errNestedInUnit
	}
	return n.guardedConn.ExecContext(ctx, query, args...)
}
