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

package main

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
)

// TestInitWritesTheQueryServicesSettings: observability-query's folder gets
// the reader login, the store, and its own settings, which load as they are.
func TestInitWritesTheQueryServicesSettings(t *testing.T) {
	clearSettings(t)
	setClickHouse(t)
	t.Setenv("MODULE_OBSERVABILITY_QUERY_ALLOWED_ORIGINS", "http://localhost:9000,http://localhost:3000")
	dir := t.TempDir()
	if err := run(context.Background(), []string{"init", dir}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	config, err := loadSettings(filepath.Join(dir, "query", "settings.yaml"), settings())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"clickhouse.url":        "http://clickhouse:8123",
		"clickhouse.database":   "otel",
		"clickhouse.user":       "amp_reader",
		"query.listen":          ":8080",
		"query.keys-file":       "/amp/keys/jwks.json",
		"query.allowed-origins": "http://localhost:9000,http://localhost:3000",
	} {
		if got := config(key); got != want {
			t.Errorf("query's %s = %q, want %q", key, got, want)
		}
	}
}

func TestServeRefusals(t *testing.T) {
	keys := filepath.Join(t.TempDir(), "jwks.json")
	querytest.WriteKeySet(t, keys, querytest.NewSigner(t, "k1"))
	for name, tc := range map[string]struct {
		env  map[string]string
		want string
	}{
		"no store":        {want: "MODULE_OBSERVABILITY_CLICKHOUSE_URL"},
		"no reader login": {env: map[string]string{"MODULE_OBSERVABILITY_CLICKHOUSE_URL": "http://127.0.0.1:1"}, want: "MODULE_OBSERVABILITY_CLICKHOUSE_USER"},
		"a wildcard origin": {env: map[string]string{
			"MODULE_OBSERVABILITY_CLICKHOUSE_URL": "http://127.0.0.1:1", "MODULE_OBSERVABILITY_CLICKHOUSE_USER": "amp_reader",
			"MODULE_OBSERVABILITY_QUERY_ALLOWED_ORIGINS": "*",
		}, want: "MODULE_OBSERVABILITY_QUERY_ALLOWED_ORIGINS"},
		"no keys file": {env: map[string]string{
			"MODULE_OBSERVABILITY_CLICKHOUSE_URL": "http://127.0.0.1:1", "MODULE_OBSERVABILITY_CLICKHOUSE_USER": "amp_reader",
			"MODULE_OBSERVABILITY_QUERY_KEYS_FILE": filepath.Join(t.TempDir(), "missing.json"),
		}, want: "keys file"},
		"an unreachable store": {env: map[string]string{
			"MODULE_OBSERVABILITY_CLICKHOUSE_URL": "http://127.0.0.1:1", "MODULE_OBSERVABILITY_CLICKHOUSE_USER": "amp_reader",
			"MODULE_OBSERVABILITY_QUERY_KEYS_FILE": keys,
		}, want: "clickhouse schema"},
	} {
		t.Run(name, func(t *testing.T) {
			clearSettings(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			err := run(context.Background(), []string{"serve"}, &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("serve = %v, want an error with %q", err, tc.want)
			}
		})
	}
}

func TestSplitList(t *testing.T) {
	if got := splitList(" a, ,b ,"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("splitList = %q", got)
	}
}

// TestServeWarnsOnceOfAnHTTPStore: an http store URL logs one warning at
// start; an https one, none.
func TestServeWarnsOnceOfAnHTTPStore(t *testing.T) {
	const warning = "observability-query: the store's passwords are sent unencrypted; use https beyond the bundled ClickHouse"
	for url, want := range map[string]int{"http://127.0.0.1:1": 1, "https://127.0.0.1:1": 0} {
		clearSettings(t)
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_URL", url)
		t.Setenv("MODULE_OBSERVABILITY_CLICKHOUSE_USER", "amp_reader")
		t.Setenv("MODULE_OBSERVABILITY_QUERY_KEYS_FILE", filepath.Join(t.TempDir(), "missing.json"))
		var out bytes.Buffer
		if err := run(context.Background(), []string{"serve"}, &out); err == nil {
			t.Fatalf("%s: serve with no keys file started", url)
		}
		if got := strings.Count(out.String(), warning); got != want {
			t.Errorf("%s: the warning was logged %d times, want %d:\n%s", url, got, want, out.String())
		}
	}
}
