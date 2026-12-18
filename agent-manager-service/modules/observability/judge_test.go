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

package observability

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// judgeKey is a key made for this run, which the tests look for wherever it must not be.
var judgeKey = "judge-" + uuid.NewString()

// judgeDoc is a JudgeConnection document with spec.
func judgeDoc(spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": apiVersion, "kind": kindJudgeConnection, "spec": spec}
}

func judgeBodyWithKey(key string) map[string]any {
	return judgeDoc(map[string]any{"baseUrl": "https://llm.example.com/v1/", "model": "gpt-4o-mini", "apiKey": key})
}

// TestJudgeConnection: the key goes to the secret store and never comes back, and a body without a key keeps it.
func TestJudgeConnection(t *testing.T) {
	w := newEvalWorld(t)
	judge := grants(PermJudgeManage)
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, judge, http.MethodGet, "/observability/judge-connection", nil, nil))

	for name, perms := range map[string]map[string]bool{"AI Lead": lead, "Developer": dev} {
		assert.Equal(t, http.StatusForbidden, w.call(t, orgA, perms, http.MethodPut, "/observability/judge-connection", judgeBodyWithKey(judgeKey), nil), name)
		assert.Equal(t, http.StatusForbidden, w.call(t, orgA, perms, http.MethodGet, "/observability/judge-connection", nil, nil), name)
	}
	assert.True(t, admin[PermJudgeManage], "Agent Manager Admin has it")

	var got JudgeConnectionDocument
	rec := w.raw(t, orgA, judge, http.MethodPut, "/observability/judge-connection", judgeBodyWithKey(judgeKey))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), judgeKey)
	assert.Equal(t, []string{orgA}, w.core.ensured, "the organization is made ready before its rows are written")
	require.Equal(t, http.StatusOK, w.call(t, orgA, judge, http.MethodGet, "/observability/judge-connection", nil, &got))
	assert.Equal(t, apiVersion, got.APIVersion)
	assert.Equal(t, kindJudgeConnection, got.Kind)
	assert.Equal(t, singletonName, got.Metadata.Name)
	assert.Equal(t, "https://llm.example.com/v1", got.Spec.BaseURL, "without its trailing slash")
	assert.Equal(t, "gpt-4o-mini", got.Spec.Model)
	assert.Nil(t, got.Spec.APIKey, "the key is never returned")
	assert.True(t, got.Status.HasAPIKey)
	assert.Equal(t, "user-"+orgA, got.Status.UpdatedBy)
	assert.False(t, got.Status.UpdateTimestamp.IsZero())
	assert.Equal(t, judgeKey, w.secrets.m[orgA+"/"+judgeKeyPath])
	rec = w.raw(t, orgA, judge, http.MethodGet, "/observability/judge-connection", nil)
	assert.NotContains(t, rec.Body.String(), judgeKey)

	// Another organization has none, and setting its own leaves orgA's alone.
	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, judge, http.MethodGet, "/observability/judge-connection", nil, nil))
	require.Equal(t, http.StatusOK, w.call(t, orgB, judge, http.MethodPut, "/observability/judge-connection",
		judgeDoc(map[string]any{"baseUrl": "http://fake-llm:8080", "model": "small"}), &got))
	assert.False(t, got.Status.HasAPIKey)
	assert.Equal(t, judgeKey, w.secrets.m[orgA+"/"+judgeKeyPath])
	assert.NotContains(t, w.secrets.m, orgB+"/"+judgeKeyPath)

	// A change without a key keeps it; one with a key replaces it.
	require.Equal(t, http.StatusOK, w.call(t, orgA, judge, http.MethodPut, "/observability/judge-connection",
		judgeDoc(map[string]any{"baseUrl": "https://llm.example.com/v1", "model": "gpt-4o"}), &got))
	assert.Equal(t, "gpt-4o", got.Spec.Model)
	assert.True(t, got.Status.HasAPIKey)
	assert.Equal(t, judgeKey, w.secrets.m[orgA+"/"+judgeKeyPath])
	require.Equal(t, http.StatusOK, w.call(t, orgA, judge, http.MethodPut, "/observability/judge-connection", judgeBodyWithKey(judgeKey+"-2"), nil))
	assert.Equal(t, judgeKey+"-2", w.secrets.m[orgA+"/"+judgeKeyPath])
	assert.NotContains(t, w.logs.String(), judgeKey)
}

// TestJudgeKeyStaysWithItsHost: a change without a key can't move the address to another scheme, host or port.
func TestJudgeKeyStaysWithItsHost(t *testing.T) {
	w := newEvalWorld(t)
	judge := grants(PermJudgeManage)
	require.Equal(t, http.StatusOK, w.call(t, orgA, judge, http.MethodPut, "/observability/judge-connection", judgeBodyWithKey(judgeKey), nil))
	for _, url := range []string{"https://evil.example.com/v1", "http://llm.example.com/v1", "https://llm.example.com:8443/v1", "https://llm.example.com.evil.io/v1"} {
		rec := w.raw(t, orgA, judge, http.MethodPut, "/observability/judge-connection", judgeDoc(map[string]any{"baseUrl": url, "model": "m"}))
		assert.Equal(t, http.StatusBadRequest, rec.Code, url)
		assert.Contains(t, rec.Body.String(), "spec.apiKey is required", url)
	}
	var got JudgeConnectionDocument
	require.Equal(t, http.StatusOK, w.call(t, orgA, judge, http.MethodGet, "/observability/judge-connection", nil, &got))
	assert.Equal(t, "https://llm.example.com/v1", got.Spec.BaseURL, "nothing changed")

	for _, url := range []string{"https://LLM.example.com/v2", "https://llm.example.com:443/v1"} {
		require.Equal(t, http.StatusOK, w.call(t, orgA, judge, http.MethodPut, "/observability/judge-connection", judgeDoc(map[string]any{"baseUrl": url, "model": "m"}), &got), url)
		assert.True(t, got.Status.HasAPIKey, url)
	}
	require.Equal(t, http.StatusOK, w.call(t, orgA, judge, http.MethodPut, "/observability/judge-connection",
		judgeDoc(map[string]any{"baseUrl": "https://other.example.com/v1", "model": "m", "apiKey": judgeKey + "-other"}), &got))
	assert.Equal(t, judgeKey+"-other", w.secrets.m[orgA+"/"+judgeKeyPath], "with its key, the address may move")

	// Without a stored key there is nothing to keep.
	require.Equal(t, http.StatusOK, w.call(t, orgB, judge, http.MethodPut, "/observability/judge-connection", judgeDoc(map[string]any{"baseUrl": "http://a.example.com", "model": "m"}), nil))
	assert.Equal(t, http.StatusOK, w.call(t, orgB, judge, http.MethodPut, "/observability/judge-connection", judgeDoc(map[string]any{"baseUrl": "http://b.example.com", "model": "m"}), nil))
}

// TestJudgeConnectionRefusals: a bad address, model or key is refused without repeating the key, and nothing is stored.
func TestJudgeConnectionRefusals(t *testing.T) {
	w := newEvalWorld(t)
	judge := grants(PermJudgeManage)
	for name, body := range map[string]map[string]any{
		"no address":        {"model": "m", "apiKey": judgeKey},
		"not http":          {"baseUrl": "ftp://llm.example.com", "model": "m", "apiKey": judgeKey},
		"a login":           {"baseUrl": "https://user:" + judgeKey + "@llm.example.com", "model": "m"},
		"a query":           {"baseUrl": "https://llm.example.com/v1?key=" + judgeKey, "model": "m"},
		"a fragment":        {"baseUrl": "https://llm.example.com/v1#x", "model": "m"},
		"no host":           {"baseUrl": "https:///v1", "model": "m"},
		"a port, no host":   {"baseUrl": "https://:443/v1", "model": "m"},
		"no model":          {"baseUrl": "https://llm.example.com", "apiKey": judgeKey},
		"a padded model":    {"baseUrl": "https://llm.example.com", "model": " m"},
		"an empty key":      {"baseUrl": "https://llm.example.com", "model": "m", "apiKey": ""},
		"a key with spaces": {"baseUrl": "https://llm.example.com", "model": "m", "apiKey": judgeKey + " x"},
		"a key on 2 lines":  {"baseUrl": "https://llm.example.com", "model": "m", "apiKey": judgeKey + "\nX-Evil: 1"},
		"a long key":        {"baseUrl": "https://llm.example.com", "model": "m", "apiKey": strings.Repeat("k", maxJudgeKey+1)},
	} {
		rec := w.raw(t, orgA, judge, http.MethodPut, "/observability/judge-connection", judgeDoc(body))
		assert.Equal(t, http.StatusBadRequest, rec.Code, name)
		assert.NotContains(t, rec.Body.String(), judgeKey, name)
	}
	named, other := judgeBodyWithKey(judgeKey), judgeBodyWithKey(judgeKey)
	named["metadata"], other["kind"] = map[string]any{"name": "second"}, kindMonitor
	for name, body := range map[string]map[string]any{"a second connection": named, "another kind": other} {
		rec := w.raw(t, orgA, judge, http.MethodPut, "/observability/judge-connection", body)
		assert.Equal(t, http.StatusBadRequest, rec.Code, name)
		assert.NotContains(t, rec.Body.String(), judgeKey, name)
	}
	assert.Empty(t, w.secrets.m)

	w.secrets.fail = errors.New("secret store down")
	rec := w.raw(t, orgA, judge, http.MethodPut, "/observability/judge-connection", judgeBodyWithKey(judgeKey))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), judgeKey)
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, judge, http.MethodGet, "/observability/judge-connection", nil, nil), "nothing was stored")
	assert.Contains(t, w.logs.String(), "setting the judge connection failed")
	assert.NotContains(t, w.logs.String(), judgeKey)
}
