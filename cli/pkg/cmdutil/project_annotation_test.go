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

package cmdutil

import "testing"

func TestProjectAnnotations(t *testing.T) {
	if got := ProjectAnnotations(""); got != nil {
		t.Errorf("empty project: got %v, want nil", got)
	}
	if got := ProjectAnnotations("  "); got != nil {
		t.Errorf("blank project: got %v, want nil", got)
	}
	got := ProjectAnnotations("proj")
	if got == nil || (*got)[AnnotationProjectID] != "proj" {
		t.Errorf("got %v, want the project-id annotation set to proj", got)
	}
}

func TestAgentAnnotations(t *testing.T) {
	if got := AgentAnnotations(" ", ""); got != nil {
		t.Errorf("blank project and agent: got %v, want nil", got)
	}
	got := AgentAnnotations("proj", "bot")
	if got == nil || (*got)[AnnotationProjectID] != "proj" || (*got)[AnnotationAgent] != "bot" {
		t.Errorf("got %v, want the project-id and agent annotations set", got)
	}
	got = AgentAnnotations("", "bot")
	if got == nil || len(*got) != 1 || (*got)[AnnotationAgent] != "bot" {
		t.Errorf("got %v, want only the agent annotation", got)
	}
}

func TestProjectOf(t *testing.T) {
	if got := ProjectOf(nil); got != "" {
		t.Errorf("nil annotations: got %q, want empty", got)
	}
	if got := ProjectOf(&map[string]string{"other": "x"}); got != "" {
		t.Errorf("missing key: got %q, want empty", got)
	}
	if got := ProjectOf(&map[string]string{AnnotationProjectID: "  proj \n"}); got != "proj" {
		t.Errorf("padded value: got %q, want trimmed proj", got)
	}
}
