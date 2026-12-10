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

package gwsvc

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithoutTargetAuthDropsEveryTargetCredential(t *testing.T) {
	in := json.RawMessage(`{"kind":"Model","spec":{"modelName":"chat","targets":[
		{"name":"a","provider":"p","auth":{"value":"sk-one"}},
		{"name":"b","provider":"p","Auth":{"value":"sk-two"}},
		{"name":"c","provider":"p"}]}}`)

	out, err := withoutTargetAuth(in)

	require.NoError(t, err)
	assert.NotContains(t, string(out), "sk-one")
	assert.NotContains(t, string(out), "sk-two")
	assert.Contains(t, string(out), `"modelName":"chat"`)
	assert.Contains(t, string(out), `"name":"c"`)
}

func TestWithoutTargetAuthFailsTheItemOnABadShape(t *testing.T) {
	for name, cfg := range map[string]string{
		"not an object":        `[]`,
		"spec not an object":   `{"spec":[]}`,
		"targets not a list":   `{"spec":{"targets":{"auth":{"value":"sk-x"}}}}`,
		"spec in another case": `{"Spec":{"targets":[{"auth":{"value":"sk-x"}}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := withoutTargetAuth(json.RawMessage(cfg))

			var item *itemError
			require.True(t, errors.As(err, &item), "%v is not an item error", err)
			assert.NotContains(t, err.Error(), "sk-x", "the error never quotes the configuration")
		})
	}
}
