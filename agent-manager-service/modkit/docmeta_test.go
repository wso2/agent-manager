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

package modkit

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProjectOf(t *testing.T) {
	require.Equal(t, "", ProjectOf(nil))
	require.Equal(t, "", ProjectOf(&map[string]string{"other": "x"}))
	require.Equal(t, "checkout", ProjectOf(&map[string]string{AnnotationProjectID: " checkout "}))
}

func TestProjectAnnotations(t *testing.T) {
	require.Nil(t, ProjectAnnotations(""))
	got := ProjectAnnotations("checkout")
	require.Equal(t, "checkout", ProjectOf(got))
}

func TestCheckAnnotations(t *testing.T) {
	require.NoError(t, CheckAnnotations(nil))
	require.NoError(t, CheckAnnotations(&map[string]string{}))
	require.NoError(t, CheckAnnotations(&map[string]string{AnnotationProjectID: "checkout"}))

	err := CheckAnnotations(&map[string]string{AnnotationProjectID: "checkout", "b/team": "x", "a/owner": "y"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "a/owner, b/team")
	require.Contains(t, err.Error(), AnnotationProjectID)
}

func TestCheckAnnotationsRefusesTheAgentAnnotation(t *testing.T) {
	both := &map[string]string{AnnotationProjectID: "checkout", AnnotationAgent: "support-bot"}
	err := CheckAnnotations(both)
	require.Error(t, err, "a kind that does not live under an agent refuses the agent annotation")
	require.Contains(t, err.Error(), AnnotationAgent)
}

func TestCheckAgentAnnotations(t *testing.T) {
	annotations := func(kv ...string) *map[string]string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return &m
	}
	cases := []struct {
		name        string
		annotations *map[string]string
		wantErr     string
	}{
		{"project and agent match", annotations(AnnotationProjectID, "checkout", AnnotationAgent, "support-bot"), ""},
		{"surrounding spaces are trimmed", annotations(AnnotationProjectID, "checkout", AnnotationAgent, " support-bot "), ""},
		{"no annotations", nil, "project must match"},
		{"other project", annotations(AnnotationProjectID, "other", AnnotationAgent, "support-bot"), "project must match"},
		{"no agent", annotations(AnnotationProjectID, "checkout"), `metadata.annotations["ai-control-plane.choreolabs.com/agent"] is required`},
		{"other agent", annotations(AnnotationProjectID, "checkout", AnnotationAgent, "other"), `agent must match the agent in the path, got "other"`},
		{"unknown annotation", annotations(AnnotationProjectID, "checkout", AnnotationAgent, "support-bot", "x/team", "y"), "x/team not supported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckAgentAnnotations(tc.annotations, "checkout", "support-bot")
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestAgentAnnotations(t *testing.T) {
	require.Nil(t, AgentAnnotations("", ""))
	require.Equal(t, map[string]string{AnnotationProjectID: "p", AnnotationAgent: "a"}, *AgentAnnotations("p", "a"))
	require.Equal(t, map[string]string{AnnotationAgent: "a"}, *AgentAnnotations("", "a"))
	require.Equal(t, "a", AgentOf(AgentAnnotations("p", " a ")))
	require.Equal(t, "", AgentOf(nil))
}
