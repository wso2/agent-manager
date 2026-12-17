// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// fullShadowPublishBody is a valid publish at every limit: 5000 agents with
// 10 pieces of evidence each, and 5000 names in each repository list.
func fullShadowPublishBody(t *testing.T) []byte {
	t.Helper()
	req := models.PublishShadowScanRequest{Complete: true}
	for i := range maxShadowPublishRepositories {
		req.ScannedRepositories = append(req.ScannedRepositories, fmt.Sprintf("repo-%d", i))
		req.FailedRepositories = append(req.FailedRepositories,
			models.PublishShadowScanFailedRepository{Name: fmt.Sprintf("failed-%d", i), Reason: "clone failed"})
	}
	for i := range maxShadowPublishAgents {
		a := models.PublishShadowScanAgent{
			ExternalID: fmt.Sprintf("repo-%d:src/agent.py:Agent", i), Name: "Agent", Repository: fmt.Sprintf("repo-%d", i),
			Attributes: map[string]any{
				"reviewedBy": "rules", "framework": "langgraph",
				"tools": []any{map[string]any{"type": "function", "name": "search"}},
			},
		}
		for j := range maxShadowPublishEvidence {
			a.Evidence = append(a.Evidence, models.PublishShadowScanSignal{
				Code: "github.d2_agent_import", Source: fmt.Sprintf("src/agent_%d.py", j),
				Observed: map[string]any{"imports": float64(j), "flag": true},
			})
		}
		req.Agents = append(req.Agents, a)
	}
	b, err := json.Marshal(req)
	require.NoError(t, err)
	return b
}

// The streaming decode gives what json.Decoder.Decode gives, and the
// SHA-256 of the raw body.
func TestDecodeShadowScanPublish_MatchesDecode(t *testing.T) {
	bodies := map[string]string{
		"empty object": `{}`,
		"null":         `null`,
		"one agent": `{"complete":true,"scannedRepositories":["a","b"],"failedRepositories":[{"name":"b","reason":"x"}],
		  "agents":[{"externalId":"e","name":"n","repository":"a","attributes":{"reviewedBy":"rules","tools":[{"type":"function","name":"f"}]},
		  "evidence":[{"code":"github.d1_agent_dependency","source":"requirements.txt","observed":{"n":1,"b":true}}]}]}`,
		"keys in another case": `{"Complete":true,"AGENTS":[{"EXTERNALID":"e","Evidence":[]}],"scannedRepositories":null}`,
		"unknown fields and null agents": `{"runnerVersion":"2","x":{"y":[1,{"z":null}]},` +
			`"agents":[null,{"externalId":"e","score":0.9,"repository":"a"}]}`,
		"repeated fields": `{"agents":[{"externalId":"b","attributes":{"x":1},"attributes":{"y":2}}],"complete":false,"complete":true}`,
		"huge numbers in unknown fields": `{"score":1e400,"agents":[{"externalId":"e","confidence":-1e400,` +
			`"extra":[1e999999,{"n":123456789012345678901234567890}]}]}`,
		"null lists and elements":            `{"agents":null,"scannedRepositories":[null,"a"],"failedRepositories":[null]}`,
		"white space around":                 " \n\t{\"agents\":[]}\r\n ",
		"a part":                             `{"part":2,"parts":3,"resultsId":"run-1","complete":true,"agents":[]}`,
		"part keys in another case and null": `{"PART":1,"Parts":2,"resultsid":"r","part":null}`,
		"full size":                          string(fullShadowPublishBody(t)),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			var want models.PublishShadowScanRequest
			require.NoError(t, json.NewDecoder(strings.NewReader(body)).Decode(&want))
			got, sum, err := DecodeShadowScanPublish(strings.NewReader(body))
			require.NoError(t, err)
			assert.Equal(t, &want, got)
			assert.Equal(t, sha256.Sum256([]byte(body)), sum, "the hash is the raw body's")
		})
	}
}

// A repeated list key replaces the earlier list: encoding/json would decode
// into the earlier list's elements instead.
func TestDecodeShadowScanPublish_RepeatedListsReplace(t *testing.T) {
	body := `{"agents":[{"externalId":"a","name":"A","evidence":[{"code":"c1"},{"code":"c2"}]},{"externalId":"z"}],` +
		`"scannedRepositories":["r1","r2"],"failedRepositories":[{"name":"f1"}],` +
		`"AGENTS":[{"externalId":"b","evidence":[{"code":"c1"}],"Evidence":[{"code":"c3"}]}],` +
		`"scannedrepositories":["r3"],"failedRepositories":null}`
	got, _, err := DecodeShadowScanPublish(strings.NewReader(body))
	require.NoError(t, err)
	assert.Equal(t, &models.PublishShadowScanRequest{
		Agents: []models.PublishShadowScanAgent{
			{ExternalID: "b", Evidence: []models.PublishShadowScanSignal{{Code: "c3"}}},
		},
		ScannedRepositories: []string{"r3"},
	}, got)
}

// A list over its limit refuses the body even when a repeated key replaces
// it later: the scan command never repeats a key, and a body that lists too
// many agents, or an agent with too much evidence, is refused either way.
func TestDecodeShadowScanPublish_ReplacedListOverALimitIsRefused(t *testing.T) {
	for name, body := range map[string]string{
		"agents":     manyJSON(`{"agents":[`, `{}`, maxShadowPublishAgents+1, `],"agents":[]}`),
		"repository": manyJSON(`{"scannedRepositories":[`, `"r"`, 5001, `],"scannedRepositories":[]}`),
		"evidence":   manyJSON(`{"agents":[{"evidence":[`, `{}`, maxShadowPublishEvidence+1, `]}],"agents":[]}`),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := DecodeShadowScanPublish(strings.NewReader(body))
			require.ErrorIs(t, err, utils.ErrInvalidInput)
		})
	}
}

// Unknown fields and the values past a limit are skipped by the
// encoding/json scanner: its nesting limit still refuses a deep value.
func TestDecodeShadowScanPublish_RefusesDeepNesting(t *testing.T) {
	deep := strings.Repeat("[", 10001) + strings.Repeat("]", 10001)
	for name, body := range map[string]string{
		"unknown field":         `{"x":` + deep + `}`,
		"unknown agent field":   `{"agents":[{"x":` + deep + `}]}`,
		"an agent past a limit": manyJSON(`{"agents":[`, `{}`, maxShadowPublishAgents, `,`+deep+`]}`),
	} {
		t.Run(name, func(t *testing.T) {
			var want models.PublishShadowScanRequest
			require.Error(t, json.Unmarshal([]byte(body), &want), "encoding/json refuses it too")
			_, _, err := DecodeShadowScanPublish(strings.NewReader(body))
			require.ErrorContains(t, err, "exceeded max depth")
		})
	}
	// Nesting under the limit is skipped.
	ok := strings.Repeat("[", 9990) + strings.Repeat("]", 9990)
	_, _, err := DecodeShadowScanPublish(strings.NewReader(`{"x":` + ok + `}`))
	require.NoError(t, err)
}

func manyJSON(prefix, elem string, n int, suffix string) string {
	return prefix + strings.TrimSuffix(strings.Repeat(elem+",", n), ",") + suffix
}

// Past a limit, the elements are counted to the end of the list, so the
// refusal states the real count and says what to do.
func TestDecodeShadowScanPublish_RefusesWithTheRealCount(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"agents": {
			manyJSON(`{"complete":true,"agents":[`, `{"externalId":"e"}`, 6000, `]}`),
			"These results list 6000 agents. One scan can take at most 5000. " +
				"Split the repositories across more than one GitHub source.",
		},
		"scanned repositories": {
			manyJSON(`{"scannedRepositories":[`, `"r"`, 6000, `]}`),
			"These results list 6000 scanned repositories. One scan can take at most 5000. " +
				"Split the repositories across more than one GitHub source.",
		},
		"failed repositories": {
			manyJSON(`{"failedRepositories":[`, `{"name":"r","reason":"x"}`, 5001, `]}`),
			"These results list 5001 repositories that could not be scanned. One scan can take at most 5000. " +
				"Split the repositories across more than one GitHub source.",
		},
		"evidence, named by an externalId that comes after it": {
			manyJSON(`{"agents":[{"externalId":"a"},{"evidence":[`, `{"code":"c"}`, 80, `],"externalId":"bot"}]}`),
			`Agent 1 ("bot") has 80 pieces of evidence; at most 10 are accepted per agent. ` +
				"Keep the first 10, as the scan command does.",
		},
		"the agent count before an agent's evidence": {
			`{"agents":[` + manyJSON(`{"externalId":"x","evidence":[`, `{}`, 60, `]},`) +
				manyJSON(``, `{"externalId":"e"}`, 5500, `]}`),
			"These results list 5501 agents. One scan can take at most 5000. " +
				"Split the repositories across more than one GitHub source.",
		},
		"a repository list after the agents before an agent's evidence": {
			manyJSON(`{"agents":[{"externalId":"x","evidence":[`, `{}`, 60, `]}],`) +
				manyJSON(`"scannedRepositories":[`, `"r"`, 5001, `]}`),
			"These results list 5001 scanned repositories. One scan can take at most 5000. " +
				"Split the repositories across more than one GitHub source.",
		},
		"the first agent with too much evidence": {
			`{"agents":[` + manyJSON(`{"externalId":"one","evidence":[`, `{}`, 11, `]},`) +
				manyJSON(`{"externalId":"two","evidence":[`, `{}`, 70, `]}]}`),
			`Agent 0 ("one") has 11 pieces of evidence; at most 10 are accepted per agent. ` +
				"Keep the first 10, as the scan command does.",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := DecodeShadowScanPublish(strings.NewReader(tc.body))
			require.ErrorIs(t, err, utils.ErrInvalidInput)
			ve := utils.IsValidationError(err)
			require.NotNil(t, ve)
			assert.Equal(t, tc.want, ve.Message)
		})
	}
	// At the limits nothing is refused.
	body := manyJSON(`{"agents":[`, manyJSON(`{"externalId":"e","evidence":[`, `{}`, maxShadowPublishEvidence, `]}`),
		maxShadowPublishAgents, `]}`)
	got, _, err := DecodeShadowScanPublish(strings.NewReader(body))
	require.NoError(t, err)
	assert.Len(t, got.Agents, maxShadowPublishAgents)
}

func TestDecodeShadowScanPublish_RefusesBadBodies(t *testing.T) {
	for name, body := range map[string]string{
		"malformed":                 `{"complete":`,
		"empty":                     ``,
		"another object after it":   `{"complete":true} {"complete":false}`,
		"a closing brace after it":  `{"complete":true}}`,
		"a closing bracket after":   `{"complete":true}]`,
		"text after it":             "{\"complete\":true}\nhello",
		"text after it, far behind": `{"complete":true}` + strings.Repeat(" ", 10000) + `x`,
		"not an object":             `[]`,
		"agents not a list":         `{"agents":{}}`,
		"an agent not an object":    `{"agents":["a"]}`,
		"wrong type":                `{"complete":"yes"}`,
		"malformed past a limit":    manyJSON(`{"agents":[`, `{}`, maxShadowPublishAgents+1, `,]}`),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := DecodeShadowScanPublish(bytes.NewReader([]byte(body)))
			require.Error(t, err)
			assert.NotErrorIs(t, err, utils.ErrInvalidInput, "a malformed body is not a limit")
		})
	}
}

// A read error, such as a body over the request's byte limit, is returned
// as it is, so the controller answers 413.
func TestDecodeShadowScanPublish_ReturnsReadErrors(t *testing.T) {
	body := `{"scannedRepositories":["` + strings.Repeat("a", 2000) + `"]}`
	r := http.MaxBytesReader(httptest.NewRecorder(), io.NopCloser(strings.NewReader(body)), 1000)
	_, _, err := DecodeShadowScanPublish(r)
	var tooLarge *http.MaxBytesError
	require.True(t, errors.As(err, &tooLarge), "%v", err)
}

// An 8 MiB body of empty agents is refused with its real count while
// holding only a few of them: the agents past the limit are counted, never
// built.
func TestDecodeShadowScanPublish_LargeBodyUsesLittleMemory(t *testing.T) {
	const size = 8 << 20
	prefix, suffix := `{"agents":[`, `{}]}`
	n := (size - len(prefix) - len(suffix)) / 3
	body := []byte(prefix + strings.Repeat("{},", n) + suffix)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, _, err := DecodeShadowScanPublish(bytes.NewReader(body))
	runtime.ReadMemStats(&after)
	ve := utils.IsValidationError(err)
	require.NotNil(t, ve, "%v", err)
	assert.Contains(t, ve.Message, fmt.Sprintf("These results list %d agents.", n+1))
	// Decoding every agent would allocate several hundred MiB; counting
	// them allocates a few.
	allocated := after.TotalAlloc - before.TotalAlloc
	assert.Less(t, allocated, uint64(16<<20), "allocated %d bytes", allocated)
}

// Values in attributes and evidence decode into maps, so their count is
// bounded across all agents, before any is decoded.
func TestDecodeShadowScanPublish_RefusesTooManyDetailValues(t *testing.T) {
	// attributes(n) holds 2n+1 values: its { and [, each {}'s {, and the
	// n-1 commas between them.
	attributes := func(n int) string {
		return `{"a":[` + strings.Repeat("{},", n-1) + `{}]}`
	}
	want := fmt.Sprintf("These results hold more than %d values", maxShadowPublishDetailValues)
	half, quarter := maxShadowPublishDetailValues/2, maxShadowPublishDetailValues/4

	t.Run("in one agent's attributes, without decoding them", func(t *testing.T) {
		body := []byte(`{"agents":[{"attributes":` + attributes(half+1) + `}]}`)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, _, err := DecodeShadowScanPublish(bytes.NewReader(body))
		runtime.ReadMemStats(&after)
		ve := utils.IsValidationError(err)
		require.NotNil(t, ve, "%v", err)
		assert.Contains(t, ve.Message, want)
		allocated := after.TotalAlloc - before.TotalAlloc
		assert.Less(t, allocated, uint64(16<<20), "allocated %d bytes", allocated)
	})
	t.Run("across agents and evidence", func(t *testing.T) {
		body := `{"agents":[{"attributes":` + attributes(quarter) + `},` +
			`{"evidence":[{"code":"D1","observed":` + attributes(quarter) + `}]}]}`
		_, _, err := DecodeShadowScanPublish(strings.NewReader(body))
		ve := utils.IsValidationError(err)
		require.NotNil(t, ve, "%v", err)
		assert.Contains(t, ve.Message, want)
	})
	t.Run("under the limit decodes", func(t *testing.T) {
		body := `{"agents":[{"attributes":` + attributes(quarter-10) + `},` +
			`{"evidence":[{"code":"D1","observed":` + attributes(quarter-10) + `}]}]}`
		req, _, err := DecodeShadowScanPublish(strings.NewReader(body))
		require.NoError(t, err)
		require.Len(t, req.Agents, 2)
		assert.Len(t, req.Agents[0].Attributes["a"], quarter-10)
		assert.Len(t, req.Agents[1].Evidence[0].Observed["a"], quarter-10)
		assert.Equal(t, "D1", req.Agents[1].Evidence[0].Code)
	})
}
