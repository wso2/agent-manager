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
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/backends"
)

// mcpSettings are controller.public_url, with no trailing slash, and
// controller.mcp_authorization_server: each https, or http on this machine, with
// no login, query or fragment, and the public URL with no path. The
// authorization server needs the public URL.
func mcpSettings(config func(string) string) (publicURL, authorizationServer string, err error) {
	const publicKey, serverKey = "controller.public_url", "controller.mcp_authorization_server"
	publicURL, authorizationServer = strings.TrimRight(config(publicKey), "/"), config(serverKey)
	if publicURL != "" && !secureURL(publicURL, true) {
		return "", "", fmt.Errorf("observability: %s must be https://host[:port], or http on localhost, with no path", backends.EnvName(publicKey))
	}
	if authorizationServer != "" && !secureURL(authorizationServer, false) {
		return "", "", fmt.Errorf("observability: %s must be an https URL, or http on localhost, with no login or query", backends.EnvName(serverKey))
	}
	if authorizationServer != "" && publicURL == "" {
		return "", "", fmt.Errorf("observability: %s is set, so set %s to observability-controller's address as MCP clients reach it", backends.EnvName(serverKey), backends.EnvName(publicKey))
	}
	return publicURL, authorizationServer, nil
}

// secureURL reports whether v is https, or http on a loopback host, with a
// host name, no login, query or fragment, and with no path when bare.
func secureURL(v string, bare bool) bool {
	u, err := url.Parse(v)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(v, "?#") || bare && u.Path != "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		ip := net.ParseIP(u.Hostname())
		return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	}
	return false
}
