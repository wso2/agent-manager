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

	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// compiled lists the compiled-in modules, in name order.
func (h *Host) compiled() []modkit.Module {
	out := make([]modkit.Module, 0, len(h.mods))
	for _, n := range h.names() {
		out = append(out, h.mods[n])
	}
	return out
}

// CheckSchema reports whether the database has every migration of the core
// and of every compiled-in module (internal/migrate): a *migrate.BehindError
// when not, naming how to bring it up to date.
func (h *Host) CheckSchema(ctx context.Context) error {
	cs, err := migrate.Components(h.driver, h.compiled())
	if err != nil {
		return err
	}
	return migrate.Check(ctx, h.db, h.driver, cs)
}
