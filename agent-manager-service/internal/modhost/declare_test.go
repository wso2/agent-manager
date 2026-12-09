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

package modhost_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// withDeleteHooks is a module whose delete hooks are set by the test.
type withDeleteHooks struct {
	testModule
	hooks func(h modkit.Hooks)
}

func (m *withDeleteHooks) DeleteHooks(h modkit.Hooks) {
	if m.hooks != nil {
		m.hooks(h)
	}
}

// What a module declares is registered whether it is on or off, so scopes,
// roles, audit classes and the event catalog don't change with amp.yaml.
func TestOffModuleDeclarationsAreRegistered(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer events.SetModuleTypes(nil)
	defer audit.SetModuleActions(nil)
	mf := manifest("t-off-decl")
	mf.Permissions = []modkit.Permission{{Name: "thing:read"}}
	mf.RoleGrants = map[string][]string{rbac.RoleDeveloper: {"thing:read"}}
	mf.AuditActions = []modkit.AuditAction{{Name: "thing:rotate", Class: "credential"}}
	mf.Events = []modkit.EventType{{Name: "t-off-decl.thing_changed", Scope: "org", Description: "A thing changed."}}
	h := migrated(t, ctx, []modkit.Module{&testModule{manifest: mf}})
	require.NoError(t, h.Boot(ctx, nil))

	owner, ok := h.Permissions().Owner("t_off_decl:thing:read")
	assert.True(t, ok, "its permission is registered")
	assert.Equal(t, "t-off-decl", owner)
	assert.Contains(t, rbac.RoleGrants(rbac.RoleDeveloper), rbac.Permission("t_off_decl:thing:read"), "and its role grants")
	assert.Equal(t, audit.ClassCredential, audit.Action("t_off_decl:thing:rotate").Class(), "and its audit actions")
	_, found := events.Lookup("t-off-decl.thing_changed")
	assert.True(t, found, "and its webhook event types")
	assert.Empty(t, h.Active())
}

// A module's delete hooks run whether it is on or off: they need only the
// database, so turning a module off never skips its "in use" check or leaves
// its rows behind. They run for deletes only.
func TestDeleteHooksRunWhileModuleOff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var validated []string
	m := &withDeleteHooks{testModule: testModule{manifest: manifest("t-off-hooks")}, hooks: func(h modkit.Hooks) {
		h.OnDelete(modkit.ResourceProject, modkit.Finalize, func(context.Context, modkit.HookRequest) error {
			return &modkit.Error{Status: http.StatusConflict, Message: `project "p" still has 1 widget`}
		})
		h.OnDelete(modkit.ResourceAgent, modkit.Validate, func(_ context.Context, req modkit.HookRequest) error {
			validated = append(validated, req.Action)
			return nil
		})
	}}
	h, g := replica(t, ctx, databases(t)[0], []modkit.Module{m})
	require.NoError(t, h.Boot(ctx, nil))

	err := g.Transaction(func(tx *gorm.DB) error {
		return h.Begin(ctx, modkit.ResourceProject).Run(ctx, tx, modkit.Finalize,
			modkit.HookRequest{Action: modkit.ActionDelete, ID: "p1"}, nil)
	})
	var me *modkit.Error
	require.True(t, errors.As(err, &me), "the off module's project hook refused: %v", err)
	assert.Equal(t, http.StatusConflict, me.Status)

	for _, action := range []string{modkit.ActionCreate, modkit.ActionDelete} {
		require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
			return h.Begin(ctx, modkit.ResourceAgent).Run(ctx, tx, modkit.Validate,
				modkit.HookRequest{Action: action, ID: "a1"}, nil)
		}))
	}
	assert.Equal(t, []string{modkit.ActionDelete}, validated, "a delete hook runs for deletes only")
}

func TestDeleteHooksRejectOtherPhases(t *testing.T) {
	for name, register := range map[string]func(h modkit.Hooks){
		"validate on a project": func(h modkit.Hooks) { h.OnDelete(modkit.ResourceProject, modkit.Validate, nopHook) },
		"apply":                 func(h modkit.Hooks) { h.OnDelete(modkit.ResourceAgent, modkit.Apply, nopHook) },
		"unknown resource":      func(h modkit.Hooks) { h.OnDelete("widget", modkit.Finalize, nopHook) },
		"nil hook":              func(h modkit.Hooks) { h.OnDelete(modkit.ResourceAgent, modkit.Finalize, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m := &withDeleteHooks{testModule: testModule{manifest: manifest("t-bad-hooks")}, hooks: register}
			h := migrated(t, ctx, []modkit.Module{m})
			assert.Error(t, h.Boot(ctx, nil), "refused at boot, even for a module that is off")
		})
	}
}

func nopHook(context.Context, modkit.HookRequest) error { return nil }
