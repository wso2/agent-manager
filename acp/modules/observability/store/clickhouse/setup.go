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
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"
)

const setupSQLHeader = `-- Written by ` + "`observability-controller init`" + ` from users.xml, for your own ClickHouse:
-- the logins, hosts, profile and grants of the bundled users file, with each
-- password as its SHA-256 hash. Apply it as an admin; it is safe to rerun.
-- Each login is left on no quota, as users.xml's default quota limits nothing.
`

// xmlElement is any element of a users file.
type xmlElement struct {
	XMLName  xml.Name
	Text     string       `xml:",chardata"`
	Elements []xmlElement `xml:",any"`
}

// sqlWord is a value written into the SQL as is: a number, an address or a hash.
var sqlWord = regexp.MustCompile(`^[0-9A-Za-z_.:/-]+$`)

// sqlName is a profile, login or setting name.
var sqlName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// sqlNumber is a setting value written unquoted.
var sqlNumber = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// SetupSQL is SQL that creates UsersFile's profiles and logins on a ClickHouse
// the operator runs, with the same password hashes, hosts, profiles and grants.
func SetupSQL(database string, passwords map[string]string) ([]byte, error) {
	file, err := UsersFile(database, passwords)
	if err != nil {
		return nil, err
	}
	return setupSQL(file)
}

// setupSQL is the SQL for the users file file.
func setupSQL(file []byte) ([]byte, error) {
	var root xmlElement
	if err := xml.Unmarshal(file, &root); err != nil {
		return nil, fmt.Errorf("clickhouse: users file: %w", err)
	}
	var out bytes.Buffer
	out.WriteString(setupSQLHeader)
	for _, section := range root.Elements {
		for _, el := range section.Elements {
			var err error
			switch section.XMLName.Local {
			case "profiles":
				err = profileSQL(&out, el)
			case "users":
				err = userSQL(&out, el)
			default:
				err = fmt.Errorf("users.xml's <%s> has no SQL form", section.XMLName.Local)
			}
			if err != nil {
				return nil, fmt.Errorf("clickhouse: %w", err)
			}
		}
	}
	return out.Bytes(), nil
}

// profileSQL writes a CREATE SETTINGS PROFILE for profile p.
func profileSQL(out *bytes.Buffer, p xmlElement) error {
	if !sqlName.MatchString(p.XMLName.Local) {
		return fmt.Errorf("profile name %q has no SQL form", p.XMLName.Local)
	}
	limits := map[string]string{}
	var limited, settings []string
	for _, s := range p.Elements {
		if s.XMLName.Local != "constraints" {
			continue
		}
		for _, c := range s.Elements {
			if !sqlName.MatchString(c.XMLName.Local) {
				return fmt.Errorf("profile %s: constraint %q has no SQL form", p.XMLName.Local, c.XMLName.Local)
			}
			var limit []string
			for _, b := range c.Elements {
				if b.XMLName.Local != "min" && b.XMLName.Local != "max" {
					return fmt.Errorf("profile %s: constraint <%s> has no SQL form", p.XMLName.Local, b.XMLName.Local)
				}
				v, err := settingValue(b.Text)
				if err != nil {
					return err
				}
				limit = append(limit, strings.ToUpper(b.XMLName.Local)+" "+v)
			}
			limits[c.XMLName.Local] = strings.Join(limit, " ")
			limited = append(limited, c.XMLName.Local)
		}
	}
	for _, s := range p.Elements {
		name := s.XMLName.Local
		if name == "constraints" {
			continue
		}
		if !sqlName.MatchString(name) {
			return fmt.Errorf("profile %s: setting %q has no SQL form", p.XMLName.Local, name)
		}
		v, err := settingValue(s.Text)
		if err != nil {
			return err
		}
		setting := name + " = " + v
		if l, ok := limits[name]; ok {
			setting += " " + l
			delete(limits, name)
		}
		settings = append(settings, setting)
	}
	for _, name := range limited {
		if l, ok := limits[name]; ok {
			settings = append(settings, name+" "+l)
		}
	}
	fmt.Fprintf(out, "CREATE SETTINGS PROFILE OR REPLACE %s SETTINGS %s;\n", p.XMLName.Local, strings.Join(settings, ", "))
	return nil
}

// userSQL writes a CREATE USER and its GRANTs for login u.
func userSQL(out *bytes.Buffer, u xmlElement) error {
	if !sqlName.MatchString(u.XMLName.Local) {
		return fmt.Errorf("user name %q has no SQL form", u.XMLName.Local)
	}
	var hash, profile string
	var hosts, grants []string
	for _, el := range u.Elements {
		text := strings.TrimSpace(el.Text)
		switch el.XMLName.Local {
		case "password_sha256_hex":
			hash = text
		case "profile":
			profile = text
		case "quota":
			if text != "default" {
				return fmt.Errorf("user %s: quota %q has no SQL form", u.XMLName.Local, text)
			}
		case "networks":
			for _, n := range el.Elements {
				ip := strings.TrimSpace(n.Text)
				if n.XMLName.Local != "ip" || !sqlWord.MatchString(ip) {
					return fmt.Errorf("user %s: network <%s>%s has no SQL form", u.XMLName.Local, n.XMLName.Local, ip)
				}
				hosts = append(hosts, "IP '"+ip+"'")
			}
		case "grants":
			for _, q := range el.Elements {
				g := strings.TrimSpace(q.Text)
				if q.XMLName.Local != "query" || !strings.HasPrefix(g, "GRANT ") || strings.ContainsAny(g, ";'\"`") || strings.Contains(g, " TO ") {
					return fmt.Errorf("user %s: grant %q has no SQL form", u.XMLName.Local, g)
				}
				grants = append(grants, g)
			}
		default:
			return fmt.Errorf("user %s: <%s> has no SQL form", u.XMLName.Local, el.XMLName.Local)
		}
	}
	if !sqlWord.MatchString(hash) || !sqlName.MatchString(profile) || len(hosts) == 0 {
		return fmt.Errorf("user %s needs a password hash, a profile and networks", u.XMLName.Local)
	}
	fmt.Fprintf(out, "CREATE USER OR REPLACE %s IDENTIFIED WITH sha256_hash BY '%s' HOST %s SETTINGS PROFILE '%s';\n",
		u.XMLName.Local, hash, strings.Join(hosts, ", "), profile)
	for _, g := range grants {
		fmt.Fprintf(out, "%s TO %s;\n", g, u.XMLName.Local)
	}
	return nil
}

// settingValue is a profile setting's value as SQL.
func settingValue(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if sqlNumber.MatchString(v) {
		return v, nil
	}
	if !sqlWord.MatchString(v) {
		return "", fmt.Errorf("setting value %q has no SQL form", v)
	}
	return "'" + v + "'", nil
}
