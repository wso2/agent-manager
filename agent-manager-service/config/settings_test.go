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

package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Settings the server never read, and the older names of settings that were
// renamed, are gone: a value under them is ignored.
func TestRemovedSettingsAreUnknown(t *testing.T) {
	reloadAfter(t)
	removed := map[string]string{
		"TLS_ENABLED":                "",
		"DEFAULT_CHAT_API_HTTP_PORT": "",
		"DEFAULT_CHAT_API_BASE_PATH": "",
		"GITHUB_TOKEN":               "",
		"AMP_PUBLIC_URL":             "SERVER_PUBLIC_URL",
		"THUNDER_PUBLIC_URL":         "THUNDER_BASE_URL",
		"AMP_SYSTEM_CLIENT_ID":       "THUNDER_CLIENT_ID",
		"AMP_SYSTEM_CLIENT_SECRET":   "THUNDER_CLIENT_SECRET",
		"AMP_API_CLIENT_ID":          "IDP_CLIENT_ID",
		"AMP_API_CLIENT_SECRET":      "IDP_CLIENT_SECRET",
	}
	unset(t, "SERVER_PUBLIC_URL", "THUNDER_BASE_URL", "THUNDER_CLIENT_ID", "THUNDER_CLIENT_SECRET",
		"IDP_CLIENT_ID", "IDP_CLIENT_SECRET")
	t.Setenv("THUNDER_CLIENT_SECRET", "s")
	for old, current := range removed {
		for _, s := range Settings {
			assert.NotEqual(t, old, s.Key, "%s is still documented", old)
		}
		t.Setenv(old, "http://old.example")
		if current != "" && current != "THUNDER_CLIENT_SECRET" {
			require.NoError(t, loadWith(t, "log_level: INFO\n"))
			assert.NotEqual(t, "http://old.example", Value(current), "%s still reads %s", current, old)
		}
	}
}

func TestRemovedKeyInFileIsIgnored(t *testing.T) {
	reloadAfter(t)
	t.Setenv("THUNDER_CLIENT_SECRET", "s")
	require.NoError(t, loadWith(t, "tls: {enabled: true}\ngithub: {token: x}\n"))
}
