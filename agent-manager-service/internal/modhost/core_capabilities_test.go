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
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
)

type fakeDirectory struct{ identityv1.Directory }

// A module finds the core's capabilities with nothing else present; a module may not provide one.
func TestCoreCapabilities(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	found := make(chan identityv1.Directory, 1)
	user := &testModule{
		manifest: manifest("t-directory-user"),
		start: func(rt modkit.Runtime) error {
			dir, ok := modkit.Lookup(rt, identityv1.ID)
			if !ok {
				return fmt.Errorf("%s not resolvable", identityv1.ID)
			}
			select {
			case found <- dir:
			default:
			}
			return nil
		},
	}
	impostor := &testModule{manifest: manifest("t-impostor"), start: func(rt modkit.Runtime) error {
		modkit.Provide(rt, identityv1.ID, identityv1.Directory(fakeDirectory{}))
		return nil
	}}
	h, g := replica(t, ctx, databases(t)[0], []modkit.Module{user, impostor})
	impl := fakeDirectory{}
	h.Attach(modhost.Deps{Capabilities: map[string]any{identityv1.ID.ID(): impl}})
	require.NoError(t, h.Boot(ctx, []string{"t-directory-user"}))
	assert.Equal(t, identityv1.Directory(impl), <-found)
	assert.Contains(t, h.Active(), "t-directory-user")

	other := modhost.NewWith(g, "sqlite", quiet, []modkit.Module{user, impostor})
	other.Attach(modhost.Deps{Capabilities: map[string]any{identityv1.ID.ID(): impl}})
	err := other.Boot(ctx, []string{"t-impostor"})
	require.Error(t, err, "a module may not provide a core capability")
	assert.Contains(t, err.Error(), "which the core provides")
	assert.Panics(t, func() {
		h.Attach(modhost.Deps{Capabilities: map[string]any{"made.up/v1": impl}})
	}, "only declared core capabilities can be attached")
}
