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

package llmprovider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func TestRunInit_WritesFolderAndNamesNextStep(t *testing.T) {
	io, _, out, _ := iostreams.Test()
	dir := filepath.Join(t.TempDir(), "custom")
	err := runInit(context.Background(), &InitOptions{IO: io, Name: "openai-main", Template: "openai", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil || len(docs) != 1 || docs[0].Kind != apply.KindLlmProvider {
		t.Fatalf("docs = %v, err = %v", docs, err)
	}
	if !strings.Contains(out.String(), "amctl apply -f "+cmdutil.ShellArg(dir)+" --dry-run") {
		t.Errorf("output = %q", out.String())
	}
}

func TestRunInit_RefusesNonEmptyDir(t *testing.T) {
	io, _, _, errOut := iostreams.Test()
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "x"), []byte("1"), 0o600)
	if err := runInit(context.Background(), &InitOptions{IO: io, Name: "p", Template: "openai", Dir: dir}); err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(errOut.String(), "not empty") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestRunInit_RejectsBadName(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	dir := filepath.Join(t.TempDir(), "d")
	if err := runInit(context.Background(), &InitOptions{IO: io, Name: "Bad Name", Template: "openai", Dir: dir}); err == nil {
		t.Fatal("want error")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("nothing may be written")
	}
}
