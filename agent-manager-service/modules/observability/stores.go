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
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/clickhouse"
)

// defaultTTLDays is how long ClickHouse keeps spans when ttl-days is unset.
const defaultTTLDays = 30

// errNoReader refuses a ClickHouse URL without the reader login, which
// ClickHouse would otherwise take as its default user.
var errNoReader = errors.New("observability: clickhouse.url is set but clickhouse.user is not (MODULE_OBSERVABILITY_CLICKHOUSE_USER)")

var _ modkit.HealthReporter = module{}

// Health reports the trace store. Nothing writes to the in-memory one, so
// without ClickHouse the traces page stays empty.
func (module) Health(_ context.Context, rt modkit.Runtime) map[string]any {
	if rt.Config("clickhouse.url") == "" {
		return map[string]any{
			"store":  "memory",
			"status": "degraded, no ClickHouse configured (MODULE_OBSERVABILITY_CLICKHOUSE_URL), so no traces are stored",
		}
	}
	return map[string]any{"store": "clickhouse"}
}

// ExternalSchema is the ClickHouse schema: applied by `amp migrate` as the
// migrator login, and read as the reader login when the module is installed
// or enabled.
func (module) ExternalSchema(config func(string) string, apply bool) (modkit.ExternalSchema, error) {
	url := config("clickhouse.url")
	if url == "" {
		return nil, fmt.Errorf("%w: no ClickHouse (MODULE_OBSERVABILITY_CLICKHOUSE_URL)", modkit.ErrNotConfigured)
	}
	cfg := clickhouse.SchemaConfig{URL: url, Database: config("clickhouse.database")}
	days, err := ttlDays(config("clickhouse.ttl-days"))
	if err != nil {
		return nil, err
	}
	if apply {
		cfg.User, cfg.Password = config("clickhouse.migrator-user"), config("clickhouse.migrator-password")
		if cfg.User == "" {
			return nil, fmt.Errorf("%w: no ClickHouse migrator login (MODULE_OBSERVABILITY_CLICKHOUSE_MIGRATOR_USER)", modkit.ErrNotConfigured)
		}
		cfg.TTLDays = days
	} else {
		cfg.User, cfg.Password = config("clickhouse.user"), config("clickhouse.password")
		if cfg.User == "" {
			return nil, errNoReader
		}
	}
	s, err := clickhouse.NewSchema(cfg, clickhouse.Migrations())
	if err != nil {
		return nil, err
	}
	return s, nil
}

// ttlDays is the configured span retention in days.
func ttlDays(v string) (int, error) {
	if v == "" {
		return defaultTTLDays, nil
	}
	days, err := strconv.Atoi(v)
	if err != nil || days <= 0 {
		return 0, fmt.Errorf("observability: clickhouse.ttl-days must be a positive number of days, not %q (MODULE_OBSERVABILITY_CLICKHOUSE_TTL_DAYS)", v)
	}
	return days, nil
}
