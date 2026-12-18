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
	"bytes"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

// TestWarnStoreSettingsNamesOnlyTheKeys: store settings set for acp-api get
// one warning that names them and none of their values; none set, nothing.
func TestWarnStoreSettingsNamesOnlyTheKeys(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	set := map[string]string{"clickhouse.url": "http://clickhouse:8123", "clickhouse.reader_password": "s3cret", "otlp_endpoint": "http://localhost:4318"}
	warnStoreSettings(func(k string) string { return set[k] }, log)
	out := logs.String()
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "acp-api no longer reads the trace store's settings") {
		t.Fatalf("want one warning, got:\n%s", out)
	}
	var line struct {
		Level    string   `json:"level"`
		Settings []string `json:"settings"`
	}
	if err := json.Unmarshal([]byte(out), &line); err != nil {
		t.Fatal(err)
	}
	if line.Level != "WARN" || !slices.Equal(line.Settings, []string{"clickhouse.url", "clickhouse.reader_password"}) {
		t.Errorf("warning = %+v, want WARN naming clickhouse.url and clickhouse.reader_password", line)
	}
	for _, v := range set {
		if strings.Contains(out, v) {
			t.Errorf("the warning holds the value %q", v)
		}
	}

	logs.Reset()
	warnStoreSettings(func(k string) string { return map[string]string{"otlp_endpoint": "http://localhost:4318"}[k] }, log)
	if logs.Len() != 0 {
		t.Errorf("no store setting set, but logged:\n%s", logs.String())
	}
}
