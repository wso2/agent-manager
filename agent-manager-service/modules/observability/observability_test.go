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
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// configRuntime answers Config from a map; nothing else is used.
type configRuntime struct {
	modkit.Runtime
	cfg map[string]string
}

func (r configRuntime) Config(key string) string { return r.cfg[key] }
func (configRuntime) Logger() *slog.Logger       { return slog.New(slog.DiscardHandler) }

func TestExternalSchemaConfig(t *testing.T) {
	cfg := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, apply := range []bool{true, false} {
		if _, err := (module{}).ExternalSchema(cfg(nil), apply); !errors.Is(err, modkit.ErrNotConfigured) {
			t.Errorf("apply=%v with no ClickHouse: %v, want ErrNotConfigured", apply, err)
		}
	}
	ch := map[string]string{"clickhouse.url": "http://clickhouse:8123", "clickhouse.user": "amp_reader"}
	if _, err := (module{}).ExternalSchema(cfg(ch), true); !errors.Is(err, modkit.ErrNotConfigured) {
		t.Errorf("migrating with no migrator login: %v, want ErrNotConfigured", err)
	}
	if s, err := (module{}).ExternalSchema(cfg(ch), false); err != nil || s.Store() != "clickhouse" {
		t.Errorf("checking with the reader login = %v, %v; want the ClickHouse schema", s, err)
	}
	ch["clickhouse.migrator-user"] = "amp_migrator"
	if s, err := (module{}).ExternalSchema(cfg(ch), true); err != nil || s.Store() != "clickhouse" {
		t.Errorf("migrating with the migrator login = %v, %v; want the ClickHouse schema", s, err)
	}
	for _, bad := range []string{"0", "-1", "thirty"} {
		ch["clickhouse.ttl-days"] = bad
		for _, apply := range []bool{true, false} {
			_, err := (module{}).ExternalSchema(cfg(ch), apply)
			if err == nil || errors.Is(err, modkit.ErrNotConfigured) || !strings.Contains(err.Error(), "MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS") {
				t.Errorf("ttl-days %q, apply=%v: %v, want a config error naming the setting", bad, apply, err)
			}
		}
	}
}
