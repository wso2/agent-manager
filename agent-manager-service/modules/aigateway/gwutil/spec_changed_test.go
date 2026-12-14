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

package gwutil

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpecChanged(t *testing.T) {
	current := map[string]any{
		"context": "/a", "version": "v1", "description": "d",
		"endpoints": []any{map[string]any{"id": "default", "security": map[string]any{"enabled": false}}},
	}
	for _, c := range []struct {
		name     string
		incoming string
		want     bool
	}{
		{"echo", `{"context":"/a","version":"v1","description":"d","endpoints":[{"id":"default","security":{"enabled":false}}]}`, false},
		{"new description", `{"context":"/a","description":"other"}`, false},
		{"omitted fields", `{"description":"x"}`, false},
		{"empty counts as omitted", `{"context":"/a","endpoints":[]}`, false},
		{"partial nested object", `{"endpoints":[{"id":"default"}]}`, false},
		{"changed scalar", `{"context":"/b"}`, true},
		{"changed nested", `{"endpoints":[{"id":"default","security":{"enabled":true}}]}`, true},
		{"added field", `{"vhost":"x.example.com"}`, true},
		{"longer list", `{"endpoints":[{"id":"default"},{"id":"two"}]}`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := SpecChanged(current, json.RawMessage(c.incoming), "description")
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestSpecChangedErrorsAndShapes(t *testing.T) {
	_, err := SpecChanged(make(chan int), map[string]any{"a": 1})
	require.Error(t, err)
	_, err = SpecChanged(map[string]any{"a": 1}, make(chan int))
	require.Error(t, err)
	_, err = SpecChanged(json.RawMessage(`{bad`), map[string]any{"a": 1})
	require.Error(t, err)
	_, err = SpecChanged(map[string]any{"a": 1}, []any{1})
	require.Error(t, err)

	changed, err := SpecChanged(map[string]any{"a": "x"}, map[string]any{"a": map[string]any{"b": 1}})
	require.NoError(t, err)
	assert.True(t, changed)
	changed, err = SpecChanged(map[string]any{"a": "x"}, map[string]any{"a": []any{1}})
	require.NoError(t, err)
	assert.True(t, changed)
	changed, err = SpecChanged(map[string]any{"a": []any{1, 2}}, map[string]any{"a": []any{1}})
	require.NoError(t, err)
	assert.True(t, changed)

	changed, err = SpecChanged(map[string]any{"a": "x"}, map[string]any{"a": nil})
	require.NoError(t, err)
	assert.False(t, changed)
}
