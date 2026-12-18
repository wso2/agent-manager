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
	"strings"
	"testing"
)

// TestMCPSettings: the public URL and the sign-in server are https, or http
// on localhost, with a host name and no query or fragment, and the sign-in
// server needs the public URL.
func TestMCPSettings(t *testing.T) {
	for _, c := range []struct {
		public, server string
		want           string
	}{
		{"", "", ""},
		{"https://obs.example.com/", "", ""},
		{"http://localhost:9098", "http://127.0.0.1:8090", ""},
		{"https://obs.example.com", "https://idp.example.com/oauth2/token", ""},
		{"http://obs.example.com", "", "CONTROLLER_PUBLIC_URL"},
		{"https://obs.example.com/mcp", "", "CONTROLLER_PUBLIC_URL"},
		{"https://user@obs.example.com", "", "CONTROLLER_PUBLIC_URL"},
		{"https://:443", "", "CONTROLLER_PUBLIC_URL"},
		{"https://obs.example.com?", "", "CONTROLLER_PUBLIC_URL"},
		{"https://obs.example.com#", "", "CONTROLLER_PUBLIC_URL"},
		{"https://obs.example.com", "http://idp.example.com", "CONTROLLER_MCP_AUTHORIZATION_SERVER"},
		{"https://obs.example.com", "https://idp.example.com?x=1", "CONTROLLER_MCP_AUTHORIZATION_SERVER"},
		{"https://obs.example.com", "https://idp.example.com/oauth2/token?", "CONTROLLER_MCP_AUTHORIZATION_SERVER"},
		{"", "https://idp.example.com", "set MODULE_OBSERVABILITY_CONTROLLER_PUBLIC_URL"},
	} {
		values := map[string]string{"controller.public_url": c.public, "controller.mcp_authorization_server": c.server}
		public, server, err := mcpSettings(func(k string) string { return values[k] })
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%q %q: %v", c.public, c.server, err)
		case c.want == "" && (public != strings.TrimRight(c.public, "/") || server != c.server):
			t.Errorf("%q %q = %q %q", c.public, c.server, public, server)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%q %q: %v, want an error naming %s", c.public, c.server, err, c.want)
		}
	}
}
