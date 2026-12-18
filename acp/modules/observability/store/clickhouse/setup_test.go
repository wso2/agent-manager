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
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testLogin is what a users file or the setup SQL gives one login.
type testLogin struct {
	Hash    string
	Hosts   []string
	Profile string
	Grants  []string
}

// usersDoc is a users file's logins and profiles.
type usersDoc struct {
	Profiles struct {
		Items []xmlNode `xml:",any"`
	} `xml:"profiles"`
	Users struct {
		Items []struct {
			XMLName xml.Name
			Hash    string   `xml:"password_sha256_hex"`
			IPs     []string `xml:"networks>ip"`
			Profile string   `xml:"profile"`
			Quota   string   `xml:"quota"`
			Grants  []string `xml:"grants>query"`
		} `xml:",any"`
	} `xml:"users"`
}

// fileLogins and fileProfiles are what the users file gives each login and
// profile; a profile maps each setting to its SQL form.
func fileLogins(t *testing.T, file []byte) (map[string]testLogin, map[string]map[string]string) {
	t.Helper()
	var doc usersDoc
	require.NoError(t, xml.Unmarshal(file, &doc))
	logins := map[string]testLogin{}
	for _, u := range doc.Users.Items {
		require.Equal(t, "default", u.Quota, "the setup SQL assigns no quota")
		grants := slices.Clone(u.Grants)
		slices.Sort(grants)
		logins[u.XMLName.Local] = testLogin{Hash: u.Hash, Hosts: u.IPs, Profile: u.Profile, Grants: grants}
	}
	profiles := map[string]map[string]string{}
	for _, p := range doc.Profiles.Items {
		settings := map[string]string{}
		for _, s := range p.Nodes {
			if s.XMLName.Local != "constraints" {
				settings[s.XMLName.Local] = s.Text
			}
		}
		for _, s := range p.Nodes {
			if s.XMLName.Local != "constraints" {
				continue
			}
			for _, c := range s.Nodes {
				for _, b := range c.Nodes {
					settings[c.XMLName.Local] += " " + strings.ToUpper(b.XMLName.Local) + " " + b.Text
				}
			}
		}
		profiles[p.XMLName.Local] = settings
	}
	return logins, profiles
}

var (
	createUser    = regexp.MustCompile(`^CREATE USER OR REPLACE (\w+) IDENTIFIED WITH sha256_hash BY '([0-9a-f]{64})' HOST (.+) SETTINGS PROFILE '(\w+)';$`)
	grantTo       = regexp.MustCompile(`^(GRANT .+) TO (\w+);$`)
	createProfile = regexp.MustCompile(`^CREATE SETTINGS PROFILE OR REPLACE (\w+) SETTINGS (.+);$`)
	hostIP        = regexp.MustCompile(`^IP '([^']+)'$`)
)

// sqlLogins and sqlProfiles are what the setup SQL gives each login and
// profile; every statement must be one of its three forms.
func sqlLogins(t *testing.T, sql []byte) (map[string]testLogin, map[string]map[string]string) {
	t.Helper()
	logins := map[string]testLogin{}
	profiles := map[string]map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(sql)), "\n") {
		if strings.HasPrefix(line, "--") {
			continue
		}
		if m := createUser.FindStringSubmatch(line); m != nil {
			var hosts []string
			for _, h := range strings.Split(m[3], ", ") {
				ip := hostIP.FindStringSubmatch(h)
				require.NotNil(t, ip, h)
				hosts = append(hosts, ip[1])
			}
			l := logins[m[1]]
			l.Hash, l.Hosts, l.Profile = m[2], hosts, m[4]
			logins[m[1]] = l
			continue
		}
		if m := grantTo.FindStringSubmatch(line); m != nil {
			l := logins[m[2]]
			l.Grants = append(l.Grants, m[1])
			slices.Sort(l.Grants)
			logins[m[2]] = l
			continue
		}
		m := createProfile.FindStringSubmatch(line)
		require.NotNil(t, m, "not a setup statement: %s", line)
		settings := map[string]string{}
		for _, s := range strings.Split(m[2], ", ") {
			name, value, _ := strings.Cut(s, " = ")
			settings[name] = value
		}
		profiles[m[1]] = settings
	}
	return logins, profiles
}

// TestSetupSQLGivesTheUsersFilesLogins: each login gets the users file's
// password hash, hosts, profile and grants, and each profile its settings.
func TestSetupSQLGivesTheUsersFilesLogins(t *testing.T) {
	for _, database := range []string{"", "traces"} {
		file, err := UsersFile(database, testPasswords())
		require.NoError(t, err)
		sql, err := SetupSQL(database, testPasswords())
		require.NoError(t, err)
		wantLogins, wantProfiles := fileLogins(t, file)
		gotLogins, gotProfiles := sqlLogins(t, sql)
		assert.Equal(t, wantLogins, gotLogins, database)
		assert.Equal(t, wantProfiles, gotProfiles, database)
		require.Len(t, gotLogins, len(testPasswords()))
		for name, password := range testPasswords() {
			sum := sha256.Sum256([]byte(password))
			assert.Equal(t, hex.EncodeToString(sum[:]), gotLogins["acp_"+name].Hash, name)
			assert.NotContains(t, string(sql), password)
		}
		db := databaseOr(database)
		assert.Contains(t, gotLogins["acp_writer"].Grants, "GRANT INSERT ON "+db+".otel_traces")
		assert.Contains(t, gotLogins["acp_reader"].Grants, "GRANT SELECT ON "+db+".acp_scores")
		assert.Equal(t, []string{"GRANT INSERT ON " + db + ".acp_scores"}, gotLogins["acp_scorer"].Grants)
		assert.Contains(t, gotLogins["acp_cleaner"].Grants, "GRANT ALTER DELETE, ALTER UPDATE(_row_exists) ON "+db+".acp_scores")
	}
}

// TestSetupSQLRefusesWhatItCannotExpress: a users file element with no SQL
// form here fails rather than being left out.
func TestSetupSQLRefusesWhatItCannotExpress(t *testing.T) {
	file, err := UsersFile("", testPasswords())
	require.NoError(t, err)
	for _, change := range [][2]string{
		{"<ip>10.0.0.0/8</ip>", "<host_regexp>.*</host_regexp>"},
		{"<quota>default</quota>", "<quota>tight</quota>"},
		{"<profile>default</profile>", "<access_management>1</access_management><profile>default</profile>"},
		{"<query>GRANT INSERT ON otel.otel_traces</query>", "<query>GRANT INSERT ON otel.otel_traces TO acp_reader</query>"},
		{"<readonly>2</readonly>", "<readonly>2'</readonly>"},
	} {
		_, err := setupSQL([]byte(strings.Replace(string(file), change[0], change[1], 1)))
		assert.Error(t, err, change[1])
	}
}
