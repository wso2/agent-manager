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

// Package sqlnames builds the names the schema gives its constraints and indexes, so code that matches a violated
// constraint by name (dberr.ConstraintName) uses the generated name rather than a copy of it.
package sqlnames

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// MaxLength is the longest table, column, index or constraint name allowed on every database.
const MaxLength = 63

// Constraint is the name the schema gives a constraint or index: prefix (pk, uq, fk, ck, idx), table and columns,
// within MaxLength: a long one ends in a short hash, so names stay unique.
func Constraint(prefix, table string, cols []string) string {
	name := prefix + "_" + table
	if len(cols) > 0 {
		name += "_" + strings.Join(cols, "_")
	}
	if len(name) <= MaxLength {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	suffix := "_" + hex.EncodeToString(sum[:])[:8]
	return name[:MaxLength-len(suffix)] + suffix
}
