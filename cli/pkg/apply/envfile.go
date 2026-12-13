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

package apply

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// Lookup has the shape of os.LookupEnv so tests and callers can supply a
// variable source without touching the process environment.
type Lookup func(name string) (string, bool)

// LoadEnvFiles reads dotenv files and returns a Lookup that consults env
// first and the files second, so a variable already exported in the shell is
// never overridden by a checked-in file. Only CHOREO_AM_ lines are parsed;
// any other line is skipped unread. A name set to different values in two
// files is an error, since neither file can be said to win.
func LoadEnvFiles(paths []string, env Lookup) (Lookup, error) {
	vars := map[string]string{}
	from := map[string]string{}
	for _, path := range paths {
		fileVars, err := readEnvFile(path)
		if err != nil {
			return nil, err
		}
		for _, kv := range fileVars {
			if prev, ok := from[kv[0]]; ok && vars[kv[0]] != kv[1] {
				// Never the values: they are secrets.
				return nil, fmt.Errorf("%s is set to different values in %s and %s", kv[0], prev, path)
			}
			vars[kv[0]], from[kv[0]] = kv[1], path
		}
	}
	return func(name string) (string, bool) {
		if env != nil {
			if v, ok := env(name); ok {
				return v, true
			}
		}
		v, ok := vars[name]
		return v, ok
	}, nil
}

// readEnvFile returns the file's final CHOREO_AM_ assignments, in the order
// each name first appears. Within one file a later line wins, as with source,
// so a repeated name never conflicts with itself.
func readEnvFile(path string) ([][2]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("reading env file %s: %w", path, err)
	}
	defer f.Close()

	var out [][2]string
	at := map[string]int{}
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		if !strings.HasPrefix(line, envPrefix) {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !validName(key) {
			return nil, fmt.Errorf("%s:%d: expected KEY=VALUE", path, n)
		}
		v, err := parseValue(val)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %s: %w", path, n, key, err)
		}
		if i, seen := at[key]; seen {
			out[i][1] = v
			continue
		}
		at[key] = len(out)
		out = append(out, [2]string{key, v})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading env file %s: %w", path, err)
	}
	return out, nil
}

func validName(s string) bool {
	for _, r := range s {
		if r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return s != ""
}

// parseValue strips surrounding quotes, which keep any # inside, and cuts an
// unquoted value at a whitespace-preceded #, as most dotenv readers and
// source do, so "KEY=sk-abc  # prod key" sends only sk-abc.
func parseValue(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s != "" && (s[0] == '"' || s[0] == '\'') {
		q := s[0]
		if len(s) >= 2 && s[len(s)-1] == q {
			return s[1 : len(s)-1], nil
		}
		end := strings.IndexByte(s[1:], q)
		if end < 0 {
			return "", fmt.Errorf("unterminated quote")
		}
		rest := strings.TrimSpace(s[end+2:])
		if !strings.HasPrefix(rest, "#") {
			return "", fmt.Errorf("unexpected text after the closing quote")
		}
		return s[1 : end+1], nil
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] == '#' && (raw[i-1] == ' ' || raw[i-1] == '\t') {
			raw = raw[:i]
			break
		}
	}
	return strings.TrimSpace(raw), nil
}
