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

// Package catalog holds the built-in evaluators, generated from amp-evaluation.
package catalog

import (
	"strings"

	"github.com/google/uuid"
)

// catalogNamespace derives a built-in evaluator's fixed ID from its identifier.
var catalogNamespace = uuid.MustParse("6ba7b810-9dad-11d1-80b4-00c04fd430c8")

// ConfigParam describes one setting an evaluator takes.
type ConfigParam struct {
	Key         string   `json:"key"`
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Required    bool     `json:"required"`
	Default     any      `json:"default,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	EnumValues  []string `json:"enumValues,omitempty"`
}

// Entry is one built-in evaluator.
type Entry struct {
	Identifier   string
	DisplayName  string
	Description  string
	Version      string
	Provider     string
	ClassName    string
	Level        string // trace, agent or llm
	Tags         []string
	ConfigSchema []ConfigParam
	Type         string // code or llm_judge
	Source       string // Python source or prompt template
}

// ID returns the evaluator's fixed UUID, the same for every org.
func (e *Entry) ID() uuid.UUID {
	return uuid.NewSHA1(catalogNamespace, []byte(e.Identifier))
}

// Get returns the built-in evaluator with this identifier, or nil.
func Get(identifier string) *Entry {
	for _, e := range entries {
		if e.Identifier == identifier {
			return e
		}
	}
	return nil
}

// List returns the built-in evaluators matching every given filter; empty filters match all.
func List(tags []string, provider, search string) []*Entry {
	var result []*Entry
	for _, e := range entries {
		if MatchesTags(e.Tags, tags) && (provider == "" || e.Provider == provider) &&
			MatchesSearch(e.DisplayName, e.Description, search) {
			result = append(result, e)
		}
	}
	return result
}

// All returns every built-in evaluator.
func All() []*Entry {
	return entries
}

// MatchesTags reports whether have holds every tag in want.
func MatchesTags(have, want []string) bool {
	for _, t := range want {
		found := false
		for _, h := range have {
			if h == t {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// MatchesSearch reports whether the name or description contains search, ignoring case.
func MatchesSearch(name, description, search string) bool {
	if search == "" {
		return true
	}
	s := strings.ToLower(search)
	return strings.Contains(strings.ToLower(name), s) || strings.Contains(strings.ToLower(description), s)
}

// floatPtr is used by the generated list for Min and Max.
func floatPtr(v float64) *float64 {
	return &v
}
