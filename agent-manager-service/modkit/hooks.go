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
	"log/slog"

	"gorm.io/gorm"
)

// Hooks is what Module.DeleteHooks registers with. Its hooks run when the core
// deletes an agent, an environment, a project, an LLM provider template, an
// LLM provider or an MCP server, whether the module is on or off, so they must
// use only the database and the module's secrets.
type Hooks interface {
	// OnDelete registers a hook for deletes of resource. phase is Validate
	// (refuse the delete, with a 409 for example; not for projects) or
	// Finalize (in the delete's transaction: remove the module's rows, record
	// work to finish later, or, for projects, refuse).
	OnDelete(resource string, phase Phase, h HookFunc)
	// DB is the database handle, as Runtime.DB, for a Validate hook to read
	// the module's own tables (its Tx is nil). A Finalize hook uses req.Tx
	// instead: on SQLite DB waits for the core's transaction, and on
	// PostgreSQL its writes escape a rollback.
	DB() *gorm.DB
	// Secrets is the module's secret store, as Runtime.Secrets.
	Secrets() Secrets
	// Logger is the module's logger.
	Logger() *slog.Logger
}
