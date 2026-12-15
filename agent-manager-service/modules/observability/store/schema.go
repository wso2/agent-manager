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
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Schema is a trace store's versioned schema. The store keeps the record of
// what it applied, next to the data it describes.
type Schema interface {
	// Store names the store in errors.
	Store() string
	// Files are the schema files, named NNN_description.<ext>.
	Files() fs.FS
	// Applied returns the version and checksum of every file the store has
	// recorded as applied.
	Applied(ctx context.Context) (map[string]string, error)
	// Apply applies one file and records its version and checksum. A file
	// that was applied but not recorded is applied again, so it must be safe
	// to repeat.
	Apply(ctx context.Context, version, checksum string, body []byte) error
	// Settle runs after the files on every migration, for settings such as a
	// retention TTL. It must be idempotent.
	Settle(ctx context.Context) error
}

// schemaFile is the name every schema file has: a three-digit version, a
// description and the store's own extension.
var schemaFile = regexp.MustCompile(`^[0-9]{3}_[a-z0-9_]+\.[a-z0-9]+$`)

// schemaVersion is one schema file.
type schemaVersion struct {
	version  string
	checksum string
	body     []byte
}

// MigrateResult is what Migrate did.
type MigrateResult struct {
	// Total is the number of schema files.
	Total int
	// Applied is how many of them this run applied.
	Applied int
}

// Migrate applies the schema files not yet applied, in order, then settles
// the store. It refuses an applied file that changed, an applied version this
// build doesn't have, and a new file that sorts before an applied one. It
// takes no lock: it runs as one step per install, and every file is safe to
// repeat.
func Migrate(ctx context.Context, s Schema) (MigrateResult, error) {
	todo, total, err := pendingVersions(ctx, s)
	res := MigrateResult{Total: total}
	if err != nil {
		return res, err
	}
	for _, v := range todo {
		if err := s.Apply(ctx, v.version, v.checksum, v.body); err != nil {
			return res, fmt.Errorf("%s schema %s: %w", s.Store(), v.version, err)
		}
		res.Applied++
	}
	if err := s.Settle(ctx); err != nil {
		return res, fmt.Errorf("%s schema: %w", s.Store(), err)
	}
	return res, nil
}

// Pending returns the versions Migrate would apply, with Migrate's refusals.
func Pending(ctx context.Context, s Schema) ([]string, error) {
	todo, _, err := pendingVersions(ctx, s)
	out := make([]string, 0, len(todo))
	for _, v := range todo {
		out = append(out, v.version)
	}
	return out, err
}

// pendingVersions returns the files not yet applied and the number of files.
func pendingVersions(ctx context.Context, s Schema) ([]schemaVersion, int, error) {
	all, err := loadSchema(s)
	if err != nil {
		return nil, 0, err
	}
	applied, err := s.Applied(ctx)
	if err != nil {
		return nil, len(all), fmt.Errorf("%s schema: reading what was applied: %w", s.Store(), err)
	}
	todo, err := pendingFrom(s.Store()+" schema", applied, all)
	return todo, len(all), err
}

// loadSchema reads the schema's files in version order; two files may not
// share a version.
func loadSchema(s Schema) ([]schemaVersion, error) {
	fsys := s.Files()
	if fsys == nil {
		return nil, nil
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("%s schema: %w", s.Store(), err)
	}
	var out []schemaVersion
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !schemaFile.MatchString(e.Name()) {
			return nil, fmt.Errorf("%s schema file %s: files are named NNN_description.<ext>", s.Store(), e.Name())
		}
		body, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("%s schema: %w", s.Store(), err)
		}
		sum := sha256.Sum256(body)
		out = append(out, schemaVersion{
			version:  strings.TrimSuffix(e.Name(), path.Ext(e.Name())),
			checksum: hex.EncodeToString(sum[:]),
			body:     body,
		})
	}
	slices.SortFunc(out, func(a, b schemaVersion) int { return strings.Compare(a.version, b.version) })
	for i := 1; i < len(out); i++ {
		if out[i].version == out[i-1].version {
			return nil, fmt.Errorf("%s schema: more than one file is version %s", s.Store(), out[i].version)
		}
	}
	return out, nil
}

// pendingFrom returns the files in all not in applied (version to checksum),
// with Migrate's refusals; what names the schema in errors.
func pendingFrom(what string, applied map[string]string, all []schemaVersion) ([]schemaVersion, error) {
	last := ""
	for v := range applied {
		last = max(last, v)
	}
	known := map[string]bool{}
	var out []schemaVersion
	for _, v := range all {
		known[v.version] = true
		sum, ok := applied[v.version]
		switch {
		case ok && sum != v.checksum:
			return nil, fmt.Errorf("%s %s changed after it was applied; add a new file instead", what, v.version)
		case ok:
		case v.version < last:
			return nil, fmt.Errorf("%s %s sorts before the applied file %s; give it a later number", what, v.version, last)
		default:
			out = append(out, v)
		}
	}
	for _, v := range slices.Sorted(maps.Keys(applied)) {
		if !known[v] {
			return nil, fmt.Errorf("%s %s is applied but not part of this build; the store is newer than this build", what, v)
		}
	}
	return out, nil
}
