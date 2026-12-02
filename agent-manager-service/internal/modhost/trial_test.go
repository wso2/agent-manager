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
	"io/fs"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// plainModule activates with nothing, or fails with err.
type plainModule struct {
	name string
	err  error
}

func (m plainModule) Manifest() modkit.Manifest {
	return modkit.Manifest{Name: m.name, Version: "1.0.0", CoreAPI: modkit.CoreAPIVersion}
}
func (plainModule) Migrations() fs.FS                                { return nil }
func (plainModule) UI() fs.FS                                        { return nil }
func (m plainModule) Activate(context.Context, modkit.Runtime) error { return m.err }

// A target that fails to activate fails the trial.
func TestTrialRefusesATargetThatFailsToActivate(t *testing.T) {
	h := NewWith(nil, "sqlite", slog.New(slog.DiscardHandler), []modkit.Module{plainModule{name: "t-a"}, plainModule{name: "t-b", err: errors.New("boom")}})

	_, err := h.trial(context.Background(), map[string]string{"t-a": StateActive}, []string{"t-a"})
	require.NoError(t, err)

	_, err = h.trial(context.Background(), map[string]string{"t-a": StateActive, "t-b": StateActive}, []string{"t-b"})
	var re *ResolveError
	require.ErrorAs(t, err, &re)
	assert.Equal(t, "t-b failed to activate: boom", re.Msg)
}
