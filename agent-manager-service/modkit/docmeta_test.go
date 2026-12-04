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

func TestCheckAnnotationsAllowsExtraKeys(t *testing.T) {
	both := &map[string]string{AnnotationProjectID: "checkout", AnnotationAgent: "support-bot"}
	require.NoError(t, CheckAnnotations(both, AnnotationAgent))

	err := CheckAnnotations(both)
	require.Error(t, err, "a kind that does not allow the agent annotation refuses it")
	require.Contains(t, err.Error(), AnnotationAgent)

	err = CheckAnnotations(&map[string]string{AnnotationAgent: "a", "x/team": "y"}, AnnotationAgent)
	require.Error(t, err)
	require.Contains(t, err.Error(), "x/team not supported")
	require.Contains(t, err.Error(), AnnotationAgent)
}

func TestAgentAnnotations(t *testing.T) {
	require.Nil(t, AgentAnnotations("", ""))
	require.Equal(t, map[string]string{AnnotationProjectID: "p", AnnotationAgent: "a"}, *AgentAnnotations("p", "a"))
	require.Equal(t, map[string]string{AnnotationAgent: "a"}, *AgentAnnotations("", "a"))
	require.Equal(t, "a", AgentOf(AgentAnnotations("p", " a ")))
	require.Equal(t, "", AgentOf(nil))
}
