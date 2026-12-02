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

package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// fakeSchema records what it applies in memory.
type fakeSchema struct {
	files   fstest.MapFS
	applied map[string]string
	order   []string
	settled int
	failOn  string
}

func (f *fakeSchema) Store() string { return "fake" }
func (f *fakeSchema) Files() fs.FS  { return f.files }

func (f *fakeSchema) Applied(context.Context) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range f.applied {
		out[k] = v
	}
	return out, nil
}

func (f *fakeSchema) Apply(_ context.Context, version, checksum string, _ []byte) error {
	if version == f.failOn {
		return errors.New("refused")
	}
	f.applied[version] = checksum
	f.order = append(f.order, version)
	return nil
}

func (f *fakeSchema) Settle(context.Context) error {
	f.settled++
	return nil
}

func sum(body string) string {
	s := sha256.Sum256([]byte(body))
	return hex.EncodeToString(s[:])
}

func newFake(files map[string]string) *fakeSchema {
	m := fstest.MapFS{}
	for name, body := range files {
		m[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return &fakeSchema{files: m, applied: map[string]string{}}
}

func TestMigrateAppliesInOrderOnceThenSettles(t *testing.T) {
	f := newFake(map[string]string{"002_b.sql": "b", "001_a.sql": "a", "010_c.sql": "c"})
	res, err := Migrate(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.order, []string{"001_a", "002_b", "010_c"}) || res.Applied != 3 || res.Total != 3 || f.settled != 1 {
		t.Fatalf("first run applied %v (%+v), settled %d", f.order, res, f.settled)
	}
	if f.applied["001_a"] != sum("a") {
		t.Errorf("checksum of 001_a = %s, want the file's SHA-256", f.applied["001_a"])
	}
	res, err = Migrate(context.Background(), f)
	if err != nil || res.Applied != 0 || len(f.order) != 3 || f.settled != 2 {
		t.Fatalf("rerun = %+v, %v; applied %v, settled %d; want nothing applied and a second settle", res, err, f.order, f.settled)
	}
	if p, err := Pending(context.Background(), f); err != nil || len(p) != 0 {
		t.Errorf("Pending after migrating = %v, %v; want none", p, err)
	}
}

func TestMigrateRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		files   map[string]string
		applied map[string]string
		want    string
	}{
		"edited applied file": {
			files: map[string]string{"001_a.sql": "a2"}, applied: map[string]string{"001_a": sum("a")},
			want: "changed after it was applied",
		},
		"unknown applied version": {
			files: map[string]string{"001_a.sql": "a"}, applied: map[string]string{"001_a": sum("a"), "002_b": sum("b")},
			want: "not part of this build",
		},
		"new file before an applied one": {
			files: map[string]string{"001_a.sql": "a", "002_b.sql": "b"}, applied: map[string]string{"002_b": sum("b")},
			want: "sorts before the applied file 002_b",
		},
		"badly named file": {
			files: map[string]string{"a.sql": "a"}, want: "files are named NNN_description",
		},
		"two files with one version": {
			files: map[string]string{"001_a.sql": "a", "001_a.txt": "b"}, want: "more than one file is version 001_a",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(tc.files)
			for k, v := range tc.applied {
				f.applied[k] = v
			}
			_, err := Migrate(context.Background(), f)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Migrate = %v, want an error with %q", err, tc.want)
			}
			if len(f.order) != 0 || f.settled != 0 {
				t.Errorf("applied %v and settled %d after a refusal; want nothing", f.order, f.settled)
			}
			if _, err := Pending(context.Background(), f); err == nil {
				t.Error("Pending accepted what Migrate refused")
			}
		})
	}
}

func TestMigrateStopsAtAFailingFile(t *testing.T) {
	f := newFake(map[string]string{"001_a.sql": "a", "002_b.sql": "b", "003_c.sql": "c"})
	f.failOn = "002_b"
	res, err := Migrate(context.Background(), f)
	if err == nil || !strings.Contains(err.Error(), "fake schema 002_b") {
		t.Fatalf("Migrate = %v, want the failing file named", err)
	}
	if res.Applied != 1 || f.settled != 0 {
		t.Errorf("applied %d and settled %d; want 1 and no settle", res.Applied, f.settled)
	}
	if p, err := Pending(context.Background(), f); err != nil || !slices.Equal(p, []string{"002_b", "003_c"}) {
		t.Errorf("Pending = %v, %v; want 002_b and 003_c", p, err)
	}
}
