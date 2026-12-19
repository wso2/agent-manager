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
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Paths from this package.
const (
	serviceRoot = "../.."
	modulePath  = "github.com/wso2/agent-manager/acp/"
	moduleDir   = "modules/observability"
)

// Packages under moduleDir: the data plane's, which only observability-controller
// links, and the test-only ones, which only tests link.
var (
	dataPlane = []string{"controller", "store", "obsinit", "planedb"}
	testOnly  = []string{"store/memory", "controller/controllertest"}
)

// deps lists the packages pkgs link, as go list -deps does.
func deps(t *testing.T, pkgs ...string) []string {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list", "-deps"}, pkgs...)...)
	cmd.Dir = serviceRoot
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps %v: %v", pkgs, err)
	}
	return strings.Fields(string(out))
}

// under reports whether pkg is dir or inside it.
func under(pkg, dir string) bool {
	return pkg == modulePath+dir || strings.HasPrefix(pkg, modulePath+dir+"/")
}

// TestAcpLinksNoDataPlane: acp's builds link the control part but no store,
// controller or data-plane init package, so no span content, store login or
// store client can be in acp.
func TestAcpLinksNoDataPlane(t *testing.T) {
	for _, cmd := range []string{"./cmd/acp", "./cmd/acp-core"} {
		linked := deps(t, cmd)
		for _, p := range linked {
			for _, dir := range dataPlane {
				if under(p, moduleDir+"/"+dir) {
					t.Errorf("%s links %s", cmd, p)
				}
			}
		}
		if cmd == "./cmd/acp" && !slices.Contains(linked, modulePath+moduleDir) {
			t.Errorf("%s doesn't link the observability module: the check above proves nothing", cmd)
		}
	}
}

// TestDataPlaneLinksNoAcp: observability-controller links only its own packages,
// pkg/ and the connection pool pkg/dbx names an error of: not the control
// part, nothing of acp's server, and no test-only package.
func TestDataPlaneLinksNoAcp(t *testing.T) {
	for _, p := range deps(t, "./cmd/observability-controller") {
		switch {
		case !strings.HasPrefix(p, modulePath):
		case under(p, "pkg"), under(p, "cmd/observability-controller"), under(p, "db/connpool"):
		case p == modulePath+moduleDir:
			t.Errorf("observability-controller links the control part")
		case slices.ContainsFunc(testOnly, func(dir string) bool { return under(p, moduleDir+"/"+dir) }):
			t.Errorf("observability-controller links the test-only %s", p)
		case under(p, moduleDir):
		default:
			t.Errorf("observability-controller links %s", p)
		}
	}
}

// TestOnlyBackendFilesNameClickHouse: outside the backend list, the
// ClickHouse backend's file and store/clickhouse/, no file of the module or
// of observability-controller names ClickHouse, so a new backend is its own file,
// its store package and one line in the list. Tests may name it, and so may
// the control part's warning about store settings set for acp.
func TestOnlyBackendFilesNameClickHouse(t *testing.T) {
	allowed := map[string]bool{
		filepath.Join("store", "backends", "backends.go"):   true,
		filepath.Join("store", "backends", "clickhouse.go"): true,
		"storesettings.go": true,
	}
	for _, root := range []string{".", filepath.Join(serviceRoot, "cmd", "observability-controller")} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case d.IsDir() && path == filepath.Join("store", "clickhouse"):
				return filepath.SkipDir
			case d.IsDir(), allowed[path], strings.HasSuffix(path, "_test.go"):
				return nil
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if bytes.Contains(bytes.ToLower(content), []byte("clickhouse")) {
				t.Errorf("%s names ClickHouse; only the backend list, its ClickHouse file and store/clickhouse/ may", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
