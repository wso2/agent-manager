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

import "log/slog"

// storeSettings are the trace store's settings, which only the data plane reads.
var storeSettings = []string{
	"clickhouse.url", "clickhouse.database", "clickhouse.reader_user", "clickhouse.reader_password",
	"clickhouse.cleaner_user", "clickhouse.cleaner_password",
	"clickhouse.scorer_user", "clickhouse.scorer_password",
	"clickhouse.migrator_user", "clickhouse.migrator_password", "clickhouse.ttl_days",
}

// warnStoreSettings logs one warning naming the trace store's settings set
// for amp-api, never their values.
func warnStoreSettings(config func(string) string, log *slog.Logger) {
	var set []string
	for _, k := range storeSettings {
		if config(k) != "" {
			set = append(set, k)
		}
	}
	if len(set) > 0 {
		log.Warn("observability: amp-api no longer reads the trace store's settings; set them for the data plane (MODULE_OBSERVABILITY_CLICKHOUSE_*)", "settings", set)
	}
}
