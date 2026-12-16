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

package modkit

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// Managed resources are core rows a module keeps in sync with an outside system, such as the LLM providers a
// connected gateway pushes. The module lists the kinds it manages in Manifest.Manages and writes them through
// CoreAPI.Managed: the core writes its own rows, records the module as their manager and locks them for users.

// ApplyOutcome is what Apply did with an item.
type ApplyOutcome string

const (
	// OutcomeCreated: no row had the handle, so the core created one the module manages.
	OutcomeCreated ApplyOutcome = "created"
	// OutcomeUpdated: the module's own row, at an older revision, now holds the item.
	OutcomeUpdated ApplyOutcome = "updated"
	// OutcomeStale: the module's own row is at the item's revision or newer; nothing was written.
	OutcomeStale ApplyOutcome = "stale"
)

// ApplyResult is the row Apply wrote, or found up to date, and what it did.
type ApplyResult struct {
	ID      string
	Outcome ApplyOutcome
}

// ManagedRow is one of a module's managed rows of a kind.
type ManagedRow struct {
	Handle   string
	ID       string
	Revision int64
}

var (
	// ErrManagedClash: the handle belongs to a row the module does not manage. Apply returns a *ClashError.
	ErrManagedClash = errors.New("modkit: the handle belongs to another owner")
	// ErrManagedUndeclared: the module does not list the kind in Manifest.Manages.
	ErrManagedUndeclared = errors.New("modkit: the module does not declare this kind")
)

// ClashError is a refused Apply. Owner is "user" for a row created in Agent Manager, "builtin" for a built-in
// one, or "module:<name>" for another module's.
type ClashError struct {
	ID    string
	Owner string
}

func (e *ClashError) Error() string {
	return fmt.Sprintf("modkit: the handle belongs to another owner (%s)", e.Owner)
}

// Is makes errors.Is(err, ErrManagedClash) true for a *ClashError.
func (e *ClashError) Is(target error) bool { return target == ErrManagedClash }

// ManagedTx is one unit of work that the core opens and commits. Apply and Release each run in a savepoint of
// their own: an error means nothing of that call was written, and the unit stays usable.
type ManagedTx interface {
	// Tx is the unit's transaction, for the module's own rows: guarded, bound by the unit's deadline, and usable
	// only until the function given to Do returns. Write the module's rows after the core's.
	Tx() *gorm.DB
	// Apply creates or updates the row of kind that spec names (by its handle), as revision, labelled with
	// sourceLabel. spec is the kind's type from modkit/contracts/managedv1.
	Apply(kind string, spec any, revision int64, sourceLabel string) (ApplyResult, error)
	// Release ends the module's management of the row: it stays, as a row users may change or delete.
	Release(kind, handle string) error
}

// ManagedResources writes the calling module's managed resources. The host binds it to the module; the
// organization comes from the context (WithOrgID).
type ManagedResources interface {
	// Do runs fn in one unit of work. If the database is busy or a credential must be staged in an external
	// vault, Do can roll back and run the whole unit again, fn included. The callback must be safe to repeat
	// and use the same resource handles and credential values on each run.
	// Do refuses a context with no organization and one inside a delete hook. Audit records follow the commit.
	Do(ctx context.Context, fn func(ctx context.Context, u ManagedTx) error) error
	// List is the module's rows of kind in the context's organization, outside any unit.
	List(ctx context.Context, kind string) ([]ManagedRow, error)
}

// UnimplementedManaged is the ManagedResources of a core that is not bound to a module: every call is
// ErrNotImplemented, so a lost binding cannot write as nobody.
type UnimplementedManaged struct{}

// Do returns ErrNotImplemented.
func (UnimplementedManaged) Do(context.Context, func(context.Context, ManagedTx) error) error {
	return ErrNotImplemented
}

// List returns ErrNotImplemented.
func (UnimplementedManaged) List(context.Context, string) ([]ManagedRow, error) {
	return nil, ErrNotImplemented
}
