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

package api

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// legacyDocGroup is the document group the product left behind when the API
// moved to /api/v2 and the group to acp.choreolabs.com/v1alpha1. It is built
// from parts so this file does not match itself.
var legacyDocGroup = []byte("ai-control-plane" + ".choreolabs.com")

// legacyGroupExemptions are repository paths (relative to the repository root)
// allowed to name the old group: records of the rename itself. Each one that
// exists must still contain the string, so a stale exemption fails as loudly
// as a missing one.
var legacyGroupExemptions = []string{
	"docs/superpowers", // the design and plan that record this rename
}

// skippedDirs are never walked: dependencies, build output, scratch.
var skippedDirs = map[string]bool{
	".git": true, "node_modules": true, "dist": true, "localdata": true,
	"tmp": true, ".tools": true, ".superpowers": true, ".venv": true,
	"venv": true, "__pycache__": true, ".claude": true,
}

// TestNoLegacyVersionStrings fails on any file in the repository that still
// names the old document group, and pins the strings that must NOT move with
// it: the internal API's /api/internal/v1 mount and the gateway's own
// gateway.choreolabs.com group.
func TestNoLegacyVersionStrings(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	exemptHits := map[string]bool{}
	var offenders []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(data, legacyDocGroup) {
			return nil
		}
		for _, ex := range legacyGroupExemptions {
			if rel == ex || strings.HasPrefix(rel, ex+"/") {
				exemptHits[ex] = true
				return nil
			}
		}
		offenders = append(offenders, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range offenders {
		t.Errorf("%s names the old document group %q; use acp.choreolabs.com", f, legacyDocGroup)
	}
	for _, ex := range legacyGroupExemptions {
		if !exemptHits[ex] {
			t.Errorf("exemption %q no longer names the old group; remove it from legacyGroupExemptions", ex)
		}
	}

	mustContain := map[string]string{
		"app.go": "/api/internal/v1/",
		filepath.Join("..", "modules", "aigateway", "gwmodels", "budget.go"):      "gateway.choreolabs.com",
		filepath.Join("..", "modules", "aigateway", "gwsvc", "budget_service.go"): "gateway.choreolabs.com",
	}
	for file, want := range mustContain {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("read %s: %v", file, err)
			continue
		}
		if !strings.Contains(string(data), want) {
			t.Errorf("%s no longer contains %q; that string is not part of the product API version and must not move", file, want)
		}
	}
}
