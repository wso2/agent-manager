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

package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuiltInEvaluatorsAreWellFormed: every built-in has a unique identifier and ID, a known kind and level, and a source.
func TestBuiltInEvaluatorsAreWellFormed(t *testing.T) {
	require.NotEmpty(t, All())
	ids, identifiers := map[string]bool{}, map[string]bool{}
	for _, e := range All() {
		assert.False(t, identifiers[e.Identifier], "%s is listed twice", e.Identifier)
		assert.False(t, ids[e.ID().String()], "%s shares its ID", e.Identifier)
		identifiers[e.Identifier], ids[e.ID().String()] = true, true
		assert.Contains(t, []string{"code", "llm_judge"}, e.Type, e.Identifier)
		assert.Contains(t, []string{"trace", "agent", "llm"}, e.Level, e.Identifier)
		assert.Contains(t, []string{"standard", "llm_judge"}, e.Provider, e.Identifier)
		assert.NotEmpty(t, e.DisplayName, e.Identifier)
		assert.NotEmpty(t, e.Source, e.Identifier)
		keys := map[string]bool{}
		for _, p := range e.ConfigSchema {
			assert.False(t, keys[p.Key], "%s declares %s twice", e.Identifier, p.Key)
			keys[p.Key] = true
		}
	}
	assert.NotEmpty(t, LLMJudgeBaseConfigSchema)
}

func TestGet(t *testing.T) {
	e := Get("accuracy")
	require.NotNil(t, e)
	assert.Equal(t, "accuracy", e.Identifier)
	assert.Equal(t, e.ID(), Get("accuracy").ID(), "the ID is the same every time")
	assert.Nil(t, Get("no-such-evaluator"))
}

func TestListFilters(t *testing.T) {
	assert.Len(t, List(nil, "", ""), len(All()))
	standard, judges := List(nil, "standard", ""), List(nil, "llm_judge", "")
	assert.NotEmpty(t, standard)
	assert.NotEmpty(t, judges)
	assert.Len(t, All(), len(standard)+len(judges))
	for _, e := range List([]string{"rule-based", "quality"}, "", "") {
		assert.Subset(t, e.Tags, []string{"rule-based", "quality"}, e.Identifier)
	}
	assert.NotEmpty(t, List([]string{"rule-based", "quality"}, "", ""))
	assert.Empty(t, List([]string{"no-such-tag"}, "", ""))
	found := List(nil, "", "LENGTH compliance")
	require.Len(t, found, 1, "search ignores case")
	assert.Equal(t, "length_compliance", found[0].Identifier)
	assert.Empty(t, List(nil, "llm_judge", "length compliance"), "filters are combined")
}

func TestMatches(t *testing.T) {
	assert.True(t, MatchesTags([]string{"a", "b"}, nil))
	assert.True(t, MatchesTags([]string{"a", "b"}, []string{"b", "a"}))
	assert.False(t, MatchesTags([]string{"a"}, []string{"a", "b"}))
	assert.True(t, MatchesSearch("Polite Reply", "", ""))
	assert.True(t, MatchesSearch("Polite Reply", "", "polite"))
	assert.True(t, MatchesSearch("x", "Checks the TONE", "tone"))
	assert.False(t, MatchesSearch("Polite Reply", "Checks the tone", "latency"))
}
