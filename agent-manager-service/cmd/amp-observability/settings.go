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
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsinit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/backends"
)

// initSettings are the keys init reads besides its backend's.
var initSettings = []backends.Setting{
	{Key: "query.file-owner", Description: "init: uid:gid observability-query's folder and files and the keys folder are given, the user it runs as; unset, they are left as created."},
	{Key: "migrate.file-owner", Description: "init: uid:gid the schema step's folder and files are given, the user it runs as; unset, they are left as created."},
	{Key: "store.file-owner", Description: "init: uid:gid the trace store's folder and files are given, the user its image runs as; unset, they are left as created."},
	{Key: "collector.file-owner", Description: "init: uid:gid the OTel collector's folder and files are given, the user its image runs as; unset, they are left as created."},
	{Key: "collector.agent-key-issuer", Default: obsinit.DefaultAgentKeyIssuer, Description: "init: the issuer of the agent keys the collector accepts. Must match the core's JWT_SIGNING_ISSUER."},
	{Key: "collector.gateway-keys-file", Description: "init: the AI Gateway's public keys file as the collector mounts it (" + obsinit.GatewayKeysFile + " in Agent Manager's Compose stack); set, the collector takes AI gateways' spans on port 4319, checking their gateway keys against it. Unset, it takes none: amp-api writes the file, so it is there only on Agent Manager's machine."},
}

// serveSettings are the keys serve reads besides its backend's. Init copies
// those that are set into observability-query's settings file.
var serveSettings = []backends.Setting{
	{Key: "query.listen", Default: defaultListen, Description: "serve: the address observability-query listens on, host:port."},
	{Key: "query.core-host", Description: "serve: Agent Manager's host name alone, with no scheme, port or path (amp.example.com). A shortcut: where they are unset, with amp.example.com, query.heartbeat-url is https://amp.example.com:9243/api/internal/v1/workloads/heartbeat, query.keys-url is https://amp.example.com/auth/external/jwks.json and query.allowed-origins is https://amp.example.com."},
	{Key: "query.allowed-origins", Description: "serve: the console origins, comma separated (scheme://host[:port]), that may read traces from a browser; unset, the origin query.core-host stands for when that is set, else no browser may."},
	{Key: "query.keys-file", Default: obsinit.KeysFile, Description: "serve: the keys file observability-query keeps, from the public keys it downloads from query.keys-url, and the collector reads. Its folder must be observability-query's to write."},
	{Key: "query.keys-url", Description: "serve: the core's public keys address, http or https (http://amp-api:8080/auth/external/jwks.json); observability-query downloads them every 5 minutes, with no credential, and keeps the last good ones. Use https beyond one machine: whoever answers here decides which agent keys and user tokens are accepted."},
	{Key: "query.key-manager-jwks-url", Description: "serve: the identity provider's public keys address, http or https, as observability-query reaches it. Unset, it is the jwks_uri of the discovery document of the issuer in query.key-manager-issuer; set it when that address can't be reached from here."},
	{Key: "query.key-manager-issuer", Default: fileLoginIssuer, Description: "serve: the issuers of the user tokens that may read traces, comma separated, as the core's KEY_MANAGER_ISSUER. The default is file login's, whose tokens the core's public keys check. An http or https URL is an identity provider's issuer: its tokens are checked with the keys its discovery document (/.well-known/openid-configuration) names, so file login's issuer must not be one."},
	{Key: "query.key-manager-audience", Default: fileLoginAudience, Description: "serve: the audiences of the user tokens that may read traces, comma separated, as the core's KEY_MANAGER_AUDIENCE; a token needs one of them. The default is file login's."},
	{Key: "query.heartbeat-url", Description: "serve: the core's workload heartbeat URL on its internal port, https only (https://amp-api:9243/api/internal/v1/workloads/heartbeat); observability-query heartbeats, leases span deletes and reports the store's health there."},
	{Key: "query.credential-file", Description: "serve: the file holding observability-query's workload credential (amp module credential observability observability-query --out)."},
	{Key: "query.core-insecure-skip-verify", Default: "false", Description: "serve: true or false. true skips checking the core's internal certificate and logs a warning at start: only for a core whose certificate is self-signed, as in the Compose stack. false checks it against the system's trust store and the heartbeat URL's host."},
	{Key: "query.runner-url", Description: "serve: the evaluation runner's address, http or https with no login (http://evaluation-runner:8080). Set, observability-query leases monitor runs and has the runner score them; unset, it runs none and asks for none. Batches carry the judge key: keep the runner on a closed network, or use https."},
	{Key: "query.runner-batch-traces", Default: "20", Description: "serve: the most traces one batch sends the runner, 1 to 20; no more than the runner's EVALUATION_RUNNER_MAX_TRACES."},
	{Key: "query.runner-batch-mb", Default: "8", Description: "serve: the most MiB one batch's body may be, 1 to 64; no more than the runner's EVALUATION_RUNNER_MAX_BODY_MB. A trace larger than this is not scored."},
	{Key: "query.runner-timeout-seconds", Default: "660", Description: "serve: how long one batch may take, 1 to 3600 seconds; longer than the runner's EVALUATION_RUNNER_BATCH_SECONDS, so the runner's own timeout answers first."},
}

// settings are every key the data plane reads: each backend's, then the
// commands'.
func settings() []backends.Setting {
	return slices.Concat(backends.Settings(), initSettings, serveSettings)
}

// loadSettings reads the settings file at path, if any, then the environment,
// which wins: MODULE_OBSERVABILITY_<KEY>, or MODULE_OBSERVABILITY_<KEY>_FILE
// naming a file that holds the value. An empty variable counts as unset. It
// refuses a key it doesn't know, a secret in the settings file, and a _FILE
// it can't read. Errors name keys and variables, never values.
func loadSettings(path string, known []backends.Setting) (func(string) string, error) {
	values := map[string]string{}
	if path != "" {
		file, err := readSettingsFile(path, known)
		if err != nil {
			return nil, err
		}
		values = file
	}
	var errs []error
	for _, s := range known {
		env := backends.EnvName(s.Key)
		if v := os.Getenv(env); v != "" {
			values[s.Key] = v
			continue
		}
		if p := os.Getenv(env + "_FILE"); p != "" {
			b, err := os.ReadFile(p) //nolint:gosec // the operator names the file
			if err != nil {
				errs = append(errs, fmt.Errorf("observability: %s_FILE: %w", env, err))
				continue
			}
			values[s.Key] = strings.TrimRight(string(b), "\r\n")
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return func(key string) string { return values[key] }, nil
}

// readSettingsFile reads a YAML mapping of keys to scalar values.
func readSettingsFile(path string, known []backends.Setting) (map[string]string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return nil, fmt.Errorf("observability: settings file: %w", err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("observability: settings file %s is not a YAML mapping of keys to values", path)
	}
	out := map[string]string{}
	for k, v := range raw {
		i := slices.IndexFunc(known, func(s backends.Setting) bool { return s.Key == k })
		switch {
		case i < 0:
			return nil, fmt.Errorf("observability: settings file %s: unknown setting %q", path, k)
		case known[i].Secret:
			return nil, fmt.Errorf("observability: settings file %s: %s is a secret; set it through %s_FILE instead", path, k, backends.EnvName(k))
		}
		switch v := v.(type) {
		case string:
			out[k] = v
		case int, bool, float64:
			out[k] = fmt.Sprint(v)
		case nil:
		default:
			return nil, fmt.Errorf("observability: settings file %s: %s must be a single value", path, k)
		}
	}
	return out, nil
}
