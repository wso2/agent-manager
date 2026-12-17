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
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// xmlNode is any XML element, with its text trimmed.
type xmlNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Text    string     `xml:",chardata"`
	Nodes   []xmlNode  `xml:",any"`
}

// parseUsers parses a users file and takes each login's password element
// out, returning the rest and the password elements by user.
func parseUsers(t *testing.T, b []byte) (xmlNode, map[string]xmlNode) {
	t.Helper()
	var root xmlNode
	require.NoError(t, xml.Unmarshal(b, &root))
	trim(&root)
	passwords := map[string]xmlNode{}
	for i, n := range root.Nodes {
		if n.XMLName.Local != "users" {
			continue
		}
		for j, user := range n.Nodes {
			var rest []xmlNode
			for _, el := range user.Nodes {
				if strings.HasPrefix(el.XMLName.Local, "password") {
					passwords[user.XMLName.Local] = el
				} else {
					rest = append(rest, el)
				}
			}
			root.Nodes[i].Nodes[j].Nodes = rest
		}
	}
	return root, passwords
}

func trim(n *xmlNode) {
	n.Text = strings.TrimSpace(n.Text)
	for i := range n.Nodes {
		trim(&n.Nodes[i])
	}
}

// testPasswords are a password per login, by name.
func testPasswords() map[string]string {
	return map[string]string{"migrator": "pw-migrator", "writer": "pw-writer", "reader": "pw-reader", "scorer": "pw-scorer", "cleaner": "pw-cleaner"}
}

// TestUsersFileChangesOnlyPasswords: profiles, networks, grants, quotas and
// users are users.xml's; each password is its SHA-256 hash.
func TestUsersFileChangesOnlyPasswords(t *testing.T) {
	out, err := UsersFile("", testPasswords())
	require.NoError(t, err)
	want, wantPasswords := parseUsers(t, UsersXML())
	got, gotPasswords := parseUsers(t, out)
	assert.Equal(t, want, got)

	require.Len(t, wantPasswords, 5)
	for user := range wantPasswords {
		el := gotPasswords[user]
		sum := sha256.Sum256([]byte(testPasswords()[strings.TrimPrefix(user, "amp_")]))
		assert.Equal(t, "password_sha256_hex", el.XMLName.Local, user)
		assert.Equal(t, hex.EncodeToString(sum[:]), el.Text, user)
		assert.Empty(t, el.Attrs, user)
	}
	assert.NotContains(t, string(out), "from_env")
	for _, p := range testPasswords() {
		assert.NotContains(t, string(out), p)
	}
}

func TestUsersFileNeedsEveryLoginsPassword(t *testing.T) {
	pw := testPasswords()
	delete(pw, "writer")
	_, err := UsersFile("", pw)
	require.ErrorContains(t, err, "no password for the writer logins")

	pw = testPasswords()
	pw["auditor"] = "pw-auditor"
	_, err = UsersFile("", pw)
	require.ErrorContains(t, err, "no auditor logins")
	for _, p := range pw {
		assert.NotContains(t, err.Error(), p)
	}
}

// grants are each user's grant queries, in order.
func grants(root xmlNode) map[string][]string {
	out := map[string][]string{}
	for _, n := range root.Nodes {
		if n.XMLName.Local != "users" {
			continue
		}
		for _, user := range n.Nodes {
			for _, el := range user.Nodes {
				if el.XMLName.Local != "grants" {
					continue
				}
				for _, q := range el.Nodes {
					out[user.XMLName.Local] = append(out[user.XMLName.Local], q.Text)
				}
			}
		}
	}
	return out
}

// TestUsersFileGrantsOnTheConfiguredDatabase: every grant is users.xml's,
// with the same privileges on the same table, in the configured database;
// nothing else differs.
func TestUsersFileGrantsOnTheConfiguredDatabase(t *testing.T) {
	out, err := UsersFile("traces", testPasswords())
	require.NoError(t, err)
	assert.NotContains(t, string(out), DefaultDatabase+".")

	want, _ := parseUsers(t, UsersXML())
	got, _ := parseUsers(t, out)
	wantGrants, gotGrants := grants(want), grants(got)
	require.Len(t, gotGrants, len(wantGrants))
	n := 0
	for user, qs := range wantGrants {
		require.Len(t, gotGrants[user], len(qs), user)
		for i, q := range qs {
			privileges, target, ok := strings.Cut(q, " ON ")
			require.True(t, ok, q)
			gotPrivileges, gotTarget, _ := strings.Cut(gotGrants[user][i], " ON ")
			assert.Equal(t, privileges, gotPrivileges, user)
			assert.Equal(t, "traces."+strings.TrimPrefix(target, DefaultDatabase+"."), gotTarget, user)
			n++
		}
	}
	assert.Positive(t, n)
	// The score table: the reader reads it, the scorer only inserts into it, and the cleaner deletes from it.
	assert.Contains(t, gotGrants["amp_reader"], "GRANT SELECT ON traces.amp_scores")
	assert.Equal(t, []string{"GRANT INSERT ON traces.amp_scores"}, gotGrants["amp_scorer"])
	assert.Contains(t, gotGrants["amp_cleaner"], "GRANT ALTER DELETE, ALTER UPDATE(_row_exists) ON traces.amp_scores")

	// With the grant targets moved, the rest is users.xml's.
	moved, _ := parseUsers(t, []byte(strings.ReplaceAll(string(UsersXML()), " ON "+DefaultDatabase+".", " ON traces.")))
	assert.Equal(t, moved, got)
}

func TestUsersFileRefusesAnInvalidDatabase(t *testing.T) {
	for _, db := range []string{"otel; DROP TABLE x", "1otel", "otel.x", "otel-traces", "system", "default", "INFORMATION_SCHEMA", "information_schema"} {
		_, err := UsersFile(db, testPasswords())
		require.ErrorContains(t, err, "MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE", db)
		for _, p := range testPasswords() {
			assert.NotContains(t, err.Error(), p)
		}
	}
}

// TestUsersFileRefusesAGrantItCannotMove: a grant not on otel.<table> would
// keep its database, so the users file is refused.
func TestUsersFileRefusesAGrantItCannotMove(t *testing.T) {
	src := strings.Replace(string(UsersXML()), "GRANT INSERT ON otel.otel_traces", "GRANT INSERT on otel.otel_traces", 1)
	_, err := usersFile([]byte(src), "traces", testPasswords())
	require.ErrorContains(t, err, "a grant not of the form")
}
