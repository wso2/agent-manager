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
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/acp/modules/observability/controller"
	"github.com/wso2/agent-manager/acp/modules/observability/obsinit"
	"github.com/wso2/agent-manager/acp/modules/observability/store/backends"
)

// initSettings are the keys init reads besides its backend's.
var initSettings = []backends.Setting{
	{Key: "controller.file_owner", Description: "init: uid:gid observability-controller's folder and files are given, the user it runs as; unset, they are left as created."},
	{Key: "migrate.file_owner", Description: "init: uid:gid the schema step's folder and files are given, the user it runs as; unset, they are left as created."},
	{Key: "store.file_owner", Description: "init: uid:gid the trace store's folder and files are given, the user its image runs as; unset, they are left as created."},
	{Key: "collector.file_owner", Description: "init: uid:gid the OTel collector's folder and files are given, the user its image runs as; unset, they are left as created."},
	{Key: "runner.file_owner", Description: "init: uid:gid the evaluation runners' folder and their copy of the runner token are given, the user the runner runs as; unset, they are left as created."},
	{Key: "collector.keys_url", Default: obsinit.DefaultKeysURL, Description: "init: observability-controller's public keys address as the collector reaches it, http or https; the collector checks agent keys and gateway keys against it and keeps the keys for 5 minutes. The default is observability-controller's service name in Compose."},
}

// serveSettings are the keys serve reads besides its backend's. Init copies
// those that are set into observability-controller's settings file.
var serveSettings = []backends.Setting{
	{Key: "controller.listen", Default: defaultListen, Description: "serve: the address observability-controller listens on, host:port."},
	{Key: "controller.runner_listen", Default: defaultRunnerListen, Description: "serve: the address of the runner port, host:port, where evaluation runners ask for work. It serves the three runner routes and nothing else, each needing the runner token, and must differ from controller.listen. Never publish it or put it behind what carries the user API: only the runners' own network reaches it."},
	{Key: "controller.runner_token_file", Default: obsinit.RunnerTokenFile, Description: "serve: the file holding the runner token, which init makes once and keeps, with a copy in the runners' folder. To change the token, delete both files and restart the plane."},
	{Key: "controller.runner_batch_traces", Default: strconv.Itoa(controller.DefaultRunnerBatchTraces), Description: "serve: the most traces in one batch handed to a runner, 1 to 1000; the runner's own limit (EVALUATION_RUNNER_MAX_TRACES) must not be lower."},
	{Key: "controller.runner_batch_mb", Default: strconv.Itoa(controller.DefaultRunnerBatchBytes >> 20), Description: "serve: the most MiB of JSON in one batch handed to a runner, 1 to 64; the runner's own limit (EVALUATION_RUNNER_MAX_BODY_MB) must not be lower."},
	{Key: "controller.judge_hosts", Description: "serve: the hosts LLM judges may be called at, comma separated. Each entry is host:port as the judge connection names it, an LLM provider's (api.openai.com:443) or an AI Gateway proxy's (gateway.example.com:443); *.example.com:443, any subdomain of example.com on that port but not example.com itself or an IP address; or * alone, every host, only on a plane that serves one organization. Names are compared as typed, lower-cased, never looked up; an address with no port has its scheme's, 80 or 443. A run whose judge connection names another host fails. Unset, every LLM judge fails; code evaluators still run. observability.yaml lists the bundled AI Gateway, api.openai.com:443 and api.anthropic.com:443."},
	{Key: "controller.core_host", Description: "serve: ACP's host name alone, with no scheme, port or path (acp.example.com). A shortcut: where they are unset, with acp.example.com, controller.channel_url is wss://acp.example.com:9243/api/internal/v1/ws/observability/connect, controller.keys_url is https://acp.example.com/auth/external/jwks.json and controller.allowed_origins is https://acp.example.com."},
	{Key: "controller.allowed_origins", Description: "serve: the console origins, comma separated (scheme://host[:port]), that may read traces from a browser; unset, the origin controller.core_host stands for when that is set, else no browser may."},
	{Key: "controller.signing_key_file", Default: obsinit.SigningKeyFile, Description: "serve: observability-controller's private key, which signs agents' span keys: made on the first start, mode 0600, and kept. Its folder must be observability-controller's to write and no other container's to read. Back it up: a new key makes every span key signed before it fail. The gateway keys' public halves are in observability-controller's own database."},
	{Key: "controller.orgs_file", Default: defaultOrgsFile, Description: "serve: the file that keeps the organizations acp says this plane serves, so after a restart reads go on before acp answers. Its folder must be observability-controller's to write; when it can't be written, the list is held in memory only, a warning is logged, and after a restart reads wait for acp."},
	{Key: "controller.encryption_key_file", Default: obsinit.EncryptionKeyFile, Description: "serve: the key observability-controller encrypts the judge connection's key with in its own database: with Compose, made on the first start, mode 0600, and kept; on Kubernetes, kept in a Secret beside the signing key. Back it up, but not to the same place as the database: whoever holds both can read the stored judge keys. When it is lost, acp sends the judge key again the next time the channel opens."},
	{Key: "controller.database_file", Default: obsinit.DatabaseFile, Description: "serve: observability-controller's own database as a SQLite file, used unless controller.database_url is set: made on the first start with its tables. It holds the copy of the evaluation settings acp sends, when each monitor runs next, the runs and their totals (kept 400 days, or as long as the traces if that is longer) and the run reports acp has not confirmed, and the gateway keys' public halves; the scores are in the trace store. Its folder must be observability-controller's to write and no other container's to read. Back it up. One observability-controller only: several copies need controller.database_url."},
	{Key: "controller.database_url", Description: "serve: observability-controller's own database as PostgreSQL, postgres://host[:port]/name?sslmode=verify-full with no login; unset, the SQLite file is used. The URL may carry only sslmode, sslrootcert, sslcert, sslkey, connect_timeout and application_name. A database of its own, never ACP's: observability-controller makes its tables there on its first start. Back it up."},
	{Key: "controller.database_user", Description: "serve: the PostgreSQL login of controller.database_url; it owns the tables."},
	{Key: "controller.database_password", Secret: true, Description: "serve: the password of controller.database_user."},
	{Key: "controller.keys_url", Description: "serve: the core's public keys address, http or https (http://acp:8080/auth/external/jwks.json), which checks user tokens with file login; unused with an identity provider. observability-controller downloads them every 5 minutes, with no credential, and keeps the last good ones in memory. Use https beyond one machine: whoever answers here decides which user tokens are accepted."},
	{Key: "controller.key_manager_jwks_url", Description: "serve: the identity provider's public keys address, http or https, as observability-controller reaches it. Unset, it is the jwks_uri of the discovery document of the issuer in controller.key_manager_issuer; set it when that address can't be reached from here."},
	{Key: "controller.key_manager_issuer", Default: fileLoginIssuer, Description: "serve: the issuers of the user tokens that may read traces, comma separated, as the core's KEY_MANAGER_ISSUER. The default is file login's, whose tokens the core's public keys check. An http or https URL is an identity provider's issuer: its tokens are checked with the keys its discovery document (/.well-known/openid-configuration) names, so file login's issuer must not be one."},
	{Key: "controller.key_manager_audience", Default: fileLoginAudience, Description: "serve: the audiences of the user tokens that may read traces, comma separated, as the core's KEY_MANAGER_AUDIENCE; a token needs one of them. The default is file login's."},
	{Key: "controller.public_url", Description: "serve: observability-controller's address as MCP clients reach it, https (http only on localhost), with no path (https://obs.example.com). Its MCP server is this address with /mcp added, and user tokens for that audience are accepted too."},
	{Key: "controller.mcp_authorization_server", Description: "serve: the sign-in server MCP clients get a token for observability-controller's MCP server from, https (http only on localhost), such as the identity provider's issuer; needs controller.public_url. Set, /.well-known/oauth-protected-resource/mcp names it and a 401 from /mcp points there. Unset, an MCP client must bring a token it already has. observability-controller creates no client at the sign-in server."},
	{Key: "controller.channel_url", Description: "serve: acp's channel address on its internal port, wss only (wss://acp:9243/api/internal/v1/ws/observability/connect); observability-controller opens one WebSocket there, with its credential in a header, and gets the span keys and gateway keys to sign, the gateway keys to cancel and the agents whose spans to delete, sends the store's health, and looks up the project and agent names of MCP tool calls over it."},
	{Key: "controller.credential_file", Description: "serve: the file holding observability-controller's workload credential (acp module credential observability observability-controller --out), which opens the channel."},
	{Key: "controller.core_insecure_skip_verify", Default: "false", Description: "serve: true or false. true skips checking the core's internal certificate and logs a warning at start: only for a core whose certificate is self-signed, as in the Compose stack. false checks it against the system's trust store and the channel URL's host."},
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

// readSettingsFile reads a YAML mapping of sections, each a mapping of names
// to scalar values (controller: {core_host: ...}), as config.yaml is written. A
// key is named by its dotted path, controller.core_host.
func readSettingsFile(path string, known []backends.Setting) (map[string]string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return nil, fmt.Errorf("observability: settings file: %w", err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("observability: settings file %s is not a YAML mapping of sections to settings", path)
	}
	out := map[string]string{}
	for _, section := range slices.Sorted(maps.Keys(raw)) {
		names, ok := raw[section].(map[string]any)
		switch {
		case raw[section] == nil && !strings.Contains(section, "."):
			continue
		case !ok || strings.Contains(section, "."):
			return nil, fmt.Errorf("observability: settings file %s: unknown setting %q; settings are nested under their section, as core_host under controller", path, section)
		}
		for _, name := range slices.Sorted(maps.Keys(names)) {
			k := section + "." + name
			i := slices.IndexFunc(known, func(s backends.Setting) bool { return s.Key == k })
			switch {
			case i < 0:
				return nil, fmt.Errorf("observability: settings file %s: unknown setting %q", path, k)
			case known[i].Secret:
				return nil, fmt.Errorf("observability: settings file %s: %s is a secret; set it through %s_FILE instead", path, k, backends.EnvName(k))
			}
			switch v := names[name].(type) {
			case string:
				out[k] = v
			case int, bool, float64:
				out[k] = fmt.Sprint(v)
			case nil:
			default:
				return nil, fmt.Errorf("observability: settings file %s: %s must be a single value", path, k)
			}
		}
	}
	return out, nil
}
