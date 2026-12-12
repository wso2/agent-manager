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

package modkit_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

func TestClashErrorIsErrManagedClash(t *testing.T) {
	err := fmt.Errorf("apply: %w", &modkit.ClashError{ID: "id-1", Owner: "user"})
	require.ErrorIs(t, err, modkit.ErrManagedClash)
	var clash *modkit.ClashError
	require.ErrorAs(t, err, &clash)
	assert.Equal(t, "user", clash.Owner)
	assert.NotErrorIs(t, err, modkit.ErrManagedUndeclared)
}

// A core that is not bound to a module writes nothing: a lost binding cannot act as nobody.
func TestUnimplementedManagedRefusesEverything(t *testing.T) {
	var m modkit.ManagedResources = modkit.UnimplementedManaged{}
	ran := false
	err := m.Do(context.Background(), func(context.Context, modkit.ManagedTx) error { ran = true; return nil })
	require.ErrorIs(t, err, modkit.ErrNotImplemented)
	assert.False(t, ran)
	_, err = m.List(context.Background(), "llm_provider/v1")
	require.ErrorIs(t, err, modkit.ErrNotImplemented)
}
