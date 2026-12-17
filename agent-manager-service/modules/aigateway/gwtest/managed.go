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

package gwtest

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
)

// AppliedItem is one Apply a FakeManaged took.
type AppliedItem struct {
	Kind        string
	Handle      string
	Spec        any
	Revision    int64
	SourceLabel string
	Result      modkit.ApplyResult
}

// FakeManaged is a modkit.ManagedResources for unit and integration tests. Do runs its function in a transaction of
// DB, as the core's unit does, and Apply keeps the rows in memory.
type FakeManaged struct {
	// DB is the database Do opens its transaction on.
	DB *gorm.DB
	// Clash makes Apply refuse a handle, keyed "kind/handle" with the kind as Apply gets it or without its version.
	Clash map[string]*modkit.ClashError
	// Refuse makes Apply fail with the error, keyed as Clash is.
	Refuse map[string]error

	mu        sync.Mutex
	DoCalls   int
	ListCalls int
	Applied   []AppliedItem
	Detached  []string
	rows      map[string]map[string]modkit.ManagedRow // by kind, then handle
	user      map[string]map[string]string            // detached rows now owned by users: id by kind, then handle
}

var _ modkit.ManagedResources = (*FakeManaged)(nil)

// Do runs fn in a transaction of DB, or with no transaction when DB is nil. When fn fails, the rows and records
// Apply and Detach kept go back to what they were, as the core rolls its unit back.
func (f *FakeManaged) Do(ctx context.Context, fn func(ctx context.Context, u modkit.ManagedTx) error) error {
	f.mu.Lock()
	f.DoCalls++
	saved := f.snapshot()
	f.mu.Unlock()
	var err error
	if f.DB == nil {
		err = fn(ctx, &fakeManagedTx{fake: f})
	} else {
		err = f.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return fn(ctx, &fakeManagedTx{fake: f, tx: tx})
		})
	}
	if err != nil {
		f.mu.Lock()
		f.restore(saved)
		f.mu.Unlock()
	}
	return err
}

type managedState struct {
	rows     map[string]map[string]modkit.ManagedRow
	user     map[string]map[string]string
	applied  int
	detached int
}

func (f *FakeManaged) snapshot() managedState {
	return managedState{
		rows: cloneNested(f.rows), user: cloneNested(f.user), applied: len(f.Applied), detached: len(f.Detached),
	}
}

func (f *FakeManaged) restore(s managedState) {
	f.rows, f.user = s.rows, s.user
	f.Applied, f.Detached = f.Applied[:s.applied], f.Detached[:s.detached]
}

func cloneNested[V any](m map[string]map[string]V) map[string]map[string]V {
	out := make(map[string]map[string]V, len(m))
	for k, inner := range m {
		out[k] = maps.Clone(inner)
	}
	return out
}

// List returns the rows Apply stored for kind.
func (f *FakeManaged) List(_ context.Context, kind string) ([]modkit.ManagedRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ListCalls++
	rows := make([]modkit.ManagedRow, 0, len(f.rows[kind]))
	for _, row := range f.rows[kind] {
		rows = append(rows, row)
	}
	return rows, nil
}

// Seed stores a row as if an earlier Apply had created it.
func (f *FakeManaged) Seed(kind string, row modkit.ManagedRow) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.put(kind, row)
}

func (f *FakeManaged) put(kind string, row modkit.ManagedRow) {
	if f.rows == nil {
		f.rows = map[string]map[string]modkit.ManagedRow{}
	}
	if f.rows[kind] == nil {
		f.rows[kind] = map[string]modkit.ManagedRow{}
	}
	f.rows[kind][row.Handle] = row
}

func (f *FakeManaged) clash(kind, handle string) *modkit.ClashError {
	return byKindHandle(f.Clash, kind, handle)
}

// byKindHandle is m's entry for the handle, keyed with the kind as Apply gets it or without its version.
func byKindHandle[V any](m map[string]V, kind, handle string) V {
	if v, ok := m[kind+"/"+handle]; ok {
		return v
	}
	name, _, _ := strings.Cut(kind, "/")
	return m[name+"/"+handle]
}

type fakeManagedTx struct {
	fake *FakeManaged
	tx   *gorm.DB
}

func (u *fakeManagedTx) Tx() *gorm.DB { return u.tx }

func (u *fakeManagedTx) Apply(kind string, spec any, revision int64, sourceLabel string) (modkit.ApplyResult, error) {
	f := u.fake
	f.mu.Lock()
	defer f.mu.Unlock()
	handle, err := specHandle(spec)
	if err != nil {
		return modkit.ApplyResult{}, err
	}
	if c := f.clash(kind, handle); c != nil {
		return modkit.ApplyResult{}, c
	}
	if err := byKindHandle(f.Refuse, kind, handle); err != nil {
		return modkit.ApplyResult{}, err
	}
	if id, ok := f.user[kind][handle]; ok {
		return modkit.ApplyResult{}, &modkit.ClashError{ID: id, Owner: "user"}
	}
	res := modkit.ApplyResult{Outcome: modkit.OutcomeStale}
	row, known := f.rows[kind][handle]
	switch {
	case !known:
		row = modkit.ManagedRow{Handle: handle, ID: uuid.Must(uuid.NewV7()).String(), Revision: revision}
		res.Outcome = modkit.OutcomeCreated
	case revision > row.Revision:
		row.Revision = revision
		res.Outcome = modkit.OutcomeUpdated
	}
	res.ID = row.ID
	f.put(kind, row)
	f.Applied = append(f.Applied, AppliedItem{
		Kind: kind, Handle: handle, Spec: spec, Revision: revision, SourceLabel: sourceLabel, Result: res,
	})
	return res, nil
}

// Detach hands the row to users, who then own the handle: an unknown handle is modkit.ErrNotFound.
func (u *fakeManagedTx) Detach(kind, handle string) error {
	f := u.fake
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.user[kind][handle]; ok {
		return &modkit.ClashError{ID: id, Owner: "user"}
	}
	row, ok := f.rows[kind][handle]
	if !ok {
		return modkit.ErrNotFound
	}
	delete(f.rows[kind], handle)
	if f.user == nil {
		f.user = map[string]map[string]string{}
	}
	if f.user[kind] == nil {
		f.user[kind] = map[string]string{}
	}
	f.user[kind][handle] = row.ID
	f.Detached = append(f.Detached, kind+"/"+handle)
	return nil
}

// specHandle is the handle a managed kind's spec names.
func specHandle(spec any) (string, error) {
	switch s := spec.(type) {
	case managedv1.Template:
		return s.Handle, nil
	case managedv1.Provider:
		return s.Handle, nil
	case managedv1.Server:
		return s.Handle, nil
	case managedv1.ModelEndpointSpec:
		return s.Handle, nil
	case managedv1.ModelSpec:
		return s.Handle, nil
	}
	return "", fmt.Errorf("gwtest.FakeManaged: unsupported spec %T", spec)
}
