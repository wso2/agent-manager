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

package aihub

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// capturedHubHooks records the hooks the module registers.
type capturedHubHooks struct {
	db    *gorm.DB
	hooks map[string]modkit.HookFunc
}

func captureHubHooks(db *gorm.DB) *capturedHubHooks {
	c := &capturedHubHooks{db: db, hooks: map[string]modkit.HookFunc{}}
	Module().DeleteHooks(c)
	return c
}

func (c *capturedHubHooks) OnDelete(resource string, phase modkit.Phase, h modkit.HookFunc) {
	c.hooks[resource+"/"+string(phase)] = h
}
func (c *capturedHubHooks) DB() *gorm.DB            { return c.db }
func (c *capturedHubHooks) Secrets() modkit.Secrets { return newFakeSecrets() }
func (c *capturedHubHooks) Logger() *slog.Logger    { return discardLogger() }

// The module removes a deleted agent's listing records in the delete's transaction; its only
// other hook guards plans that have subscriptions.
func TestDeleteHooksFinalizeAgents(t *testing.T) {
	hooks := captureHubHooks(nil)
	assert.Len(t, hooks.hooks, 2)
	assert.NotNil(t, hooks.hooks[modkit.ResourceSubscriptionPlan+"/"+string(modkit.Validate)], "the plan lock")
	assert.NotNil(t, hooks.hooks[modkit.ResourceAgent+"/"+string(modkit.Finalize)], "a Finalize hook on agents")
}
