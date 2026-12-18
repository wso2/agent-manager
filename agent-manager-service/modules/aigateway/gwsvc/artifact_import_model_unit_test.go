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

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
)

// A target's auth is a credential: every one is dropped, whatever its case, and the rest of the push is kept.
func TestWithoutTargetAuthDropsEveryTargetCredential(t *testing.T) {
	in := json.RawMessage(`{"kind":"Model","metadata":{"name":"gpt"},"spec":{"modelName":"gpt-4o","targets":[` +
		`{"name":"a","provider":"p","auth":{"value":"sk-ONE"}},{"name":"b","provider":"q","Auth":{"value":"sk-TWO"}}]}}`)

	out, err := withoutTargetAuth(in)

	require.NoError(t, err)
	assert.NotContains(t, string(out), "sk-ONE")
	assert.NotContains(t, string(out), "sk-TWO")
	var doc pushedModel
	require.NoError(t, json.Unmarshal(out, &doc))
	assert.Equal(t, "gpt", doc.Metadata.Name)
	assert.Equal(t, "gpt-4o", doc.Spec.ModelName)
	require.Len(t, doc.Spec.Targets, 2)
	assert.Equal(t, "q", doc.Spec.Targets[1].Provider)

	same, err := withoutTargetAuth(json.RawMessage(`{"kind":"Model"}`))
	require.NoError(t, err)
	assert.JSONEq(t, `{"kind":"Model"}`, string(same), "a push with no spec is left as it is")
}

// A push the module can't strip fails the item, rather than being kept with a credential in it.
func TestWithoutTargetAuthFailsTheItemOnABadShape(t *testing.T) {
	for name, cfg := range map[string]string{
		"not an object":           `[]`,
		"spec not an object":      `{"spec":[]}`,
		"targets not a list":      `{"spec":{"targets":{"auth":"sk"}}}`,
		"spec in another case":    `{"Spec":{"targets":[{"auth":"sk"}]}}`,
		"targets in another case": `{"spec":{"Targets":[{"auth":"sk"}]}}`,
		"both spellings":          `{"spec":{"targets":[],"TARGETS":[{"auth":"sk"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := withoutTargetAuth(json.RawMessage(cfg))
			var item *itemError
			require.True(t, errors.As(err, &item), "%v", err)
		})
	}
}

func TestModelFromPush(t *testing.T) {
	known := func(handle string) (string, error) {
		if handle == "missing" {
			return "", newItemError("LLM provider %q does not exist", handle)
		}
		return "id-" + handle, nil
	}
	push := func(spec string) json.RawMessage {
		return json.RawMessage(`{"kind":"Model","metadata":{"name":"gpt"},"spec":` + spec + `}`)
	}

	spec, gw, err := modelFromPush(push(`{"displayName":"GPT","version":"v1.0","modelName":"gpt-4o","endpoints":["partners"],`+
		`"routing":{"policy":{"name":"model-round-robin","version":"v1"}},`+
		`"targets":[{"name":"gpt-4o","provider":"openai","alias":"o"}],"policies":[{"name":"p","version":"v1"}],`+
		`"faultPolicies":[{"name":"f","version":"v1"}]}`), known)
	require.NoError(t, err)
	assert.Equal(t, "gpt", spec.Handle)
	assert.Equal(t, []string{"partners"}, spec.Endpoints)
	assert.Equal(t, []managedv1.ModelTarget{{Provider: "openai", Name: "gpt-4o", Alias: "o"}}, spec.Targets)
	assert.JSONEq(t, `{"policy":{"name":"model-round-robin","version":"v1"}}`, string(spec.Routing),
		"routing is passed to the core as pushed")
	assert.Equal(t, importedProviderCreator, gw.CreatedBy)
	require.Len(t, gw.Policies, 1)
	require.Len(t, gw.FaultPolicies, 1)

	for name, tc := range map[string]struct{ spec, want string }{
		"no model name":    {`{"displayName":"GPT","version":"v1.0","targets":[{"name":"a","provider":"p"}]}`, "needs a displayName, a version and a modelName"},
		"no targets":       {`{"displayName":"GPT","version":"v1.0","modelName":"m"}`, "at least one target"},
		"unknown provider": {`{"displayName":"GPT","version":"v1.0","modelName":"m","targets":[{"name":"a","provider":"missing"}]}`, `targets[0]: LLM provider "missing"`},
		"not a Model":      {`[]`, "not a valid Model"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := modelFromPush(push(tc.spec), known)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}
