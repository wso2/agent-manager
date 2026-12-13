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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExporterConfigRefusesWhatTheStoreRefuses: a URL without http(s), or
// with a username, password, query or fragment, or a database unsafe in SQL,
// is never written for the collector, and the error holds no secret.
func TestExporterConfigRefusesWhatTheStoreRefuses(t *testing.T) {
	for _, tc := range []struct{ url, database, want string }{
		{"clickhouse:8123", "", "MODULE_OBSERVABILITY_CLICKHOUSE_URL"},
		{"http://amp_writer@clickhouse:8123", "", "must not hold a login"},
		{"http://default:s3cret@clickhouse:8123", "", "must not hold a login"},
		{"http://clickhouse:8123/?password=s3cret", "", "must not have a query or fragment"},
		{"http://clickhouse:8123/?", "", "must not have a query or fragment"},
		{"http://clickhouse:8123/#s3cret", "", "must not have a query or fragment"},
		{"http://default:s3cret@clickhouse:8123/?x=s3cret", "", "must not have a query or fragment"},
		{"http://clickhouse:8123", "otel; DROP TABLE x", "MODULE_OBSERVABILITY_CLICKHOUSE_DATABASE"},
	} {
		_, err := ExporterConfig(tc.url, tc.database, "/etc/otelcol-contrib/writer-password")
		require.ErrorContains(t, err, tc.want, tc.url)
		assert.NotContains(t, err.Error(), "s3cret")
	}
}
