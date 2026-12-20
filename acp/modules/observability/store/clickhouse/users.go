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

package clickhouse

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

//go:embed users.xml
var usersXML []byte

// UsersXML is users.xml, whose logins read their passwords from ClickHouse's
// environment.
func UsersXML() []byte { return bytes.Clone(usersXML) }

// passwordFromEnv is a login's password element in users.xml; its group is
// the login's name.
var passwordFromEnv = regexp.MustCompile(`<password from_env="ACP_CLICKHOUSE_([A-Z]+)_PASSWORD"/>`)

// leadingComment is users.xml's opening comment, which describes passwords
// set in the environment.
var leadingComment = regexp.MustCompile(`(?s)\A<!--.*?-->\n`)

// grantTarget is the database a grant in users.xml is on, DefaultDatabase;
// its group is the grant up to the database.
var grantTarget = regexp.MustCompile(`(<query>GRANT [^<]* ON )` + DefaultDatabase + `\.`)

const usersFileHeader = "<!-- Written by `observability-controller init` from users.xml: each login's password is its SHA-256 hash, and each grant is on the configured database. -->\n"

// UsersFile is users.xml with each login's password as its SHA-256 hash,
// from passwords by login name (migrator, writer, reader, scorer, cleaner), and each
// grant on database ("" is DefaultDatabase) instead of DefaultDatabase.
func UsersFile(database string, passwords map[string]string) ([]byte, error) {
	return usersFile(usersXML, database, passwords)
}

// usersFile is UsersFile of the users file src.
func usersFile(src []byte, database string, passwords map[string]string) ([]byte, error) {
	database = databaseOr(database)
	if err := CheckDatabase(database); err != nil {
		return nil, err
	}
	var missing []string
	used := map[string]bool{}
	out := passwordFromEnv.ReplaceAllFunc(src, func(m []byte) []byte {
		name := strings.ToLower(string(passwordFromEnv.FindSubmatch(m)[1]))
		p := passwords[name]
		if p == "" {
			missing = append(missing, name)
			return m
		}
		used[name] = true
		sum := sha256.Sum256([]byte(p))
		return []byte("<password_sha256_hex>" + hex.EncodeToString(sum[:]) + "</password_sha256_hex>")
	})
	if len(missing) > 0 {
		return nil, fmt.Errorf("clickhouse: no password for the %s logins", strings.Join(missing, ", "))
	}
	var extra []string
	for name := range passwords {
		if !used[name] {
			extra = append(extra, name)
		}
	}
	if len(extra) > 0 {
		slices.Sort(extra)
		return nil, fmt.Errorf("clickhouse: users.xml has no %s logins", strings.Join(extra, ", "))
	}
	if bytes.Contains(out, []byte("from_env")) {
		return nil, fmt.Errorf("clickhouse: users.xml has a password element other than <password from_env=\"ACP_CLICKHOUSE_<LOGIN>_PASSWORD\"/>")
	}
	if bytes.Count(out, []byte("<query>")) != len(grantTarget.FindAllIndex(out, -1)) {
		return nil, fmt.Errorf("clickhouse: users.xml has a grant not of the form <query>GRANT ... ON %s.<table></query>", DefaultDatabase)
	}
	out = grantTarget.ReplaceAll(out, []byte("${1}"+database+"."))
	return append([]byte(usersFileHeader), leadingComment.ReplaceAll(out, nil)...), nil
}
