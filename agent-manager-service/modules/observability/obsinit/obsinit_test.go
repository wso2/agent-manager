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

package obsinit

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/initfiles"
)

// logins are two logins observability-query reads, one the schema step
// reads and one the collector reads.
var logins = []Login{
	{Name: "migrator", Dir: MigrateDir},
	{Name: "reader", Dir: QueryDir},
	{Name: "cleaner", Dir: QueryDir},
	{Name: "writer", Dir: CollectorDir},
}

// usersFile renders a line per login with its password's SHA-256 hash.
func usersFile() *UsersFile { return hashesFile("users") }

// hashesFile is a file named name with a line per login and its password's SHA-256 hash.
func hashesFile(name string) *UsersFile {
	return &UsersFile{Name: name, Render: func(pw map[string]string) ([]byte, error) {
		var b strings.Builder
		for _, l := range logins {
			fmt.Fprintf(&b, "%s %x\n", l.Name, sha256.Sum256([]byte(pw[l.Name])))
		}
		return []byte(b.String()), nil
	}}
}

// testExporter writes to a store as the writer login.
func testExporter() *Exporter {
	return &Exporter{ID: "store", Config: "endpoint: http://store:8123\npassword: ${file:" + CollectorPasswordFile("writer") + "}\n"}
}

// testStore is the logins, the users and setup files, the schema step's
// settings and the exporter.
func testStore() Store {
	return Store{Logins: logins, UsersFile: usersFile(), SetupFile: hashesFile("setup"), Exporter: testExporter(), Settings: map[string]map[string]string{
		MigrateDir: {"store.url": "http://store:8123", "store.migrator-user": "amp_migrator"},
	}}
}

// testConfig is testStore with owners and the agent key settings.
func testConfig(owners map[string]*initfiles.Owner) Config {
	return Config{
		Store: testStore(), Owners: owners,
		AgentKeyIssuer: DefaultAgentKeyIssuer, KeysURL: "http://amp-api:8080/auth/external/jwks.json",
	}
}

// readFile reads a file under dir.
func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(b)
}

// readPasswords reads each login's password by name.
func readPasswords(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, l := range logins {
		out[l.Name] = readFile(t, dir, filepath.Join(l.Dir, passwordFile(l.Name)))
	}
	return out
}

func TestWriteKeepsPasswords(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(nil)
	require.NoError(t, Write(cfg, dir))
	first := readPasswords(t, dir)
	seen := map[string]bool{}
	for name, p := range first {
		assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]{64}$`), p, name)
		assert.False(t, seen[p], "%s's password is another login's", name)
		seen[p] = true
	}
	users := readFile(t, dir, filepath.Join(StoreDir, "users"))
	for name, p := range first {
		assert.Contains(t, users, fmt.Sprintf("%s %x", name, sha256.Sum256([]byte(p))))
	}
	conf := readFile(t, dir, filepath.Join(CollectorDir, CollectorConfigFile))
	require.NoError(t, Write(cfg, dir))
	assert.Equal(t, first, readPasswords(t, dir), "a rerun replaced a password")
	assert.Equal(t, users, readFile(t, dir, filepath.Join(StoreDir, "users")), "a rerun changed the users file")
	assert.Equal(t, conf, readFile(t, dir, filepath.Join(CollectorDir, CollectorConfigFile)), "a rerun changed the collector's config")
}

func TestWriteWritesEachFoldersSettings(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(nil)
	require.NoError(t, Write(cfg, dir))
	var got map[string]string
	require.NoError(t, yaml.Unmarshal([]byte(readFile(t, dir, filepath.Join(MigrateDir, SettingsFile))), &got))
	assert.Equal(t, cfg.Store.Settings[MigrateDir], got)
	_, err := os.Stat(filepath.Join(dir, QueryDir, SettingsFile))
	assert.ErrorIs(t, err, fs.ErrNotExist, "a folder with no settings got a settings file")

	// A rerun with other settings rewrites them and keeps the passwords.
	pw := readPasswords(t, dir)
	cfg.Store.Settings[MigrateDir]["store.url"] = "http://other:8123"
	require.NoError(t, Write(cfg, dir))
	assert.Contains(t, readFile(t, dir, filepath.Join(MigrateDir, SettingsFile)), "http://other:8123")
	assert.Equal(t, pw, readPasswords(t, dir))
}

// distinctOwners gives each private folder the current user and a group of
// its own, so a file's group shows whose owner it got; nil when the user is
// in too few groups.
func distinctOwners(t *testing.T) (map[string]*initfiles.Owner, map[string]uint32) {
	t.Helper()
	groups, err := os.Getgroups()
	require.NoError(t, err)
	slices.Sort(groups)
	groups = slices.Compact(groups)
	if len(groups) < len(privateDirs) {
		return nil, nil
	}
	owners, gids := map[string]*initfiles.Owner{}, map[string]uint32{}
	for i, d := range privateDirs {
		o, err := initfiles.ParseOwner(fmt.Sprintf("%d:%d", os.Getuid(), groups[i]))
		require.NoError(t, err)
		owners[d], gids[d] = o, uint32(groups[i])
	}
	return owners, gids
}

// gidOf is a file's group.
func gidOf(t *testing.T, path string) uint32 {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Sys().(*syscall.Stat_t).Gid
}

// TestEachPasswordOnlyInItsReadersFolder: a password is in one file, in its
// reader's folder, mode 0600 and given to that reader's owner; every folder
// opens only to its owner.
func TestEachPasswordOnlyInItsReadersFolder(t *testing.T) {
	owners, gids := distinctOwners(t)
	if owners == nil {
		t.Log("the user is in too few groups: owners are not checked")
	}
	dir := t.TempDir()
	require.NoError(t, Write(testConfig(owners), dir))

	pw := readPasswords(t, dir)
	for _, l := range logins {
		var holders []string
		require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if err == nil && bytes.Contains(b, []byte(pw[l.Name])) {
				rel, _ := filepath.Rel(dir, path)
				holders = append(holders, rel)
			}
			return err
		}))
		want := filepath.Join(l.Dir, passwordFile(l.Name))
		assert.Equal(t, []string{want}, holders, "files holding the %s password", l.Name)
		info, err := os.Stat(filepath.Join(dir, want))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), want)
		if owners != nil {
			assert.Equal(t, gids[l.Dir], gidOf(t, filepath.Join(dir, want)), "%s's group", want)
		}
	}
	for f, d := range map[string]string{
		filepath.Join(MigrateDir, SettingsFile): MigrateDir, filepath.Join(StoreDir, "users"): StoreDir,
		filepath.Join(StoreDir, "setup"): StoreDir, filepath.Join(CollectorDir, CollectorConfigFile): CollectorDir,
	} {
		info, err := os.Stat(filepath.Join(dir, f))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), f)
		if owners != nil {
			assert.Equal(t, gids[d], gidOf(t, filepath.Join(dir, f)), "%s's group", f)
		}
	}
	for _, d := range privateDirs {
		info, err := os.Stat(filepath.Join(dir, d))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "folder %s", d)
		if owners != nil {
			assert.Equal(t, gids[d], gidOf(t, filepath.Join(dir, d)), "folder %s's group", d)
		}
	}
}

// TestWriteLeavesTheKeysFolderToTheRefresher: the keys folder is created
// empty with the collector's owner, and a rerun leaves the refresher's file.
func TestWriteLeavesTheKeysFolderToTheRefresher(t *testing.T) {
	owners, gids := distinctOwners(t)
	if owners == nil {
		t.Log("the user is in too few groups: owners are not checked")
	}
	dir := t.TempDir()
	require.NoError(t, Write(testConfig(owners), dir))
	keys := filepath.Join(dir, KeysDir)
	entries, err := os.ReadDir(keys)
	require.NoError(t, err)
	assert.Empty(t, entries, "Write put a file in the keys folder")
	if owners != nil {
		assert.Equal(t, gids[CollectorDir], gidOf(t, keys), "the keys folder's group")
	}

	const refreshed = `{"keys":[{"kty":"RSA","kid":"k1","n":"AQAB","e":"AQAB"}]}`
	file := filepath.Join(KeysDir, filepath.Base(KeysFile))
	require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(refreshed), 0o644))
	require.NoError(t, Write(testConfig(owners), dir))
	assert.Equal(t, refreshed, readFile(t, dir, file), "a rerun changed the refresher's keys file")
}

func TestWriteRefusesAPasswordTheStoreWouldRead(t *testing.T) {
	dir := t.TempDir()
	err := Write(Config{Store: Store{Logins: []Login{{Name: "writer", Dir: StoreDir}}}}, dir)
	require.ErrorContains(t, err, "writer login")
	entries, err := os.ReadDir(filepath.Join(dir, StoreDir))
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestWriteRefusesSettingsOutsideTheCommandsFolders(t *testing.T) {
	for _, d := range []string{StoreDir, CollectorDir, "elsewhere"} {
		err := Write(Config{Store: Store{Settings: map[string]map[string]string{d: {"a": "b"}}}}, t.TempDir())
		require.ErrorContains(t, err, "is not observability-query's or the schema step's folder", d)
	}
}

func TestWriteRefusesABlankPassword(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, QueryDir), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, QueryDir, passwordFile("reader")), []byte("\n"), 0o600))
	err := Write(Config{Store: Store{Logins: logins}}, dir)
	require.ErrorContains(t, err, "query/reader-password is blank; delete it")
}

func TestWriteRefusesAUsersFileHoldingAPassword(t *testing.T) {
	dir := t.TempDir()
	leaky := &UsersFile{Name: "users", Render: func(pw map[string]string) ([]byte, error) {
		return []byte("reader " + pw["reader"]), nil
	}}
	for _, store := range []Store{{Logins: logins, UsersFile: leaky}, {Logins: logins, SetupFile: leaky}} {
		err := Write(Config{Store: store}, dir)
		require.ErrorContains(t, err, "holds the reader password")
		assert.NotContains(t, err.Error(), readPasswords(t, dir)["reader"])
		_, err = os.Stat(filepath.Join(dir, StoreDir, "users"))
		assert.ErrorIs(t, err, fs.ErrNotExist)
	}
}

func TestWriteRefusesSettingsHoldingAPassword(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, Write(Config{Store: Store{Logins: logins}}, dir))
	pw := readPasswords(t, dir)
	leaky := Store{Logins: logins, Settings: map[string]map[string]string{MigrateDir: {"note": pw["reader"]}}}
	err := Write(Config{Store: leaky}, dir)
	require.ErrorContains(t, err, "holds the reader password")
	assert.NotContains(t, err.Error(), pw["reader"])
	_, err = os.Stat(filepath.Join(dir, MigrateDir, SettingsFile))
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

// TestWriteErrorsHoldNoPassword: a run that fails after writing passwords
// does not report them.
func TestWriteErrorsHoldNoPassword(t *testing.T) {
	dir := t.TempDir()
	// The collector's password path is a directory, so its login fails last.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, CollectorDir, passwordFile("writer")), 0o700))
	err := Write(Config{Store: Store{Logins: logins}}, dir)
	require.ErrorContains(t, err, "writer password")
	for _, l := range logins[:3] {
		assert.NotContains(t, err.Error(), readFile(t, dir, filepath.Join(l.Dir, passwordFile(l.Name))))
	}
}

// dig is the value at keys in a parsed YAML document.
func dig(t *testing.T, v any, keys ...string) any {
	t.Helper()
	for _, k := range keys {
		m, ok := v.(map[string]any)
		require.True(t, ok, "no mapping at %s", k)
		v = m[k]
	}
	return v
}

// TestCollectorConfig: the key is checked by the oidc extension, request
// headers stay out of the pipeline, the sender's identity is replaced by the
// key's, spans without one are dropped, and only the store's exporter runs.
func TestCollectorConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(nil)
	cfg.AgentKeyIssuer = `https://idp.example:8443/realms/a "b"`
	require.NoError(t, Write(cfg, dir))
	var c map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(readFile(t, dir, filepath.Join(CollectorDir, CollectorConfigFile))), &c))

	// Keys come only from the refresher's file: no jwks_url, no discovery.
	assert.Equal(t, []any{map[string]any{"issuer_url": cfg.AgentKeyIssuer, "public_keys_file": KeysFile, "ignore_audience": true}},
		dig(t, c, "extensions", "oidc", "providers"))

	protocols := dig(t, c, "receivers", "otlp", "protocols").(map[string]any)
	require.Len(t, protocols, 1, "only OTLP over HTTP")
	http := protocols["http"].(map[string]any)
	assert.Equal(t, map[string]any{"authenticator": "oidc"}, http["auth"])
	assert.Equal(t, false, http["include_metadata"])
	assert.Positive(t, http["max_request_body_size"])

	claims := map[string]string{}
	var set []any
	for _, a := range dig(t, c, "processors", "resource/agent-key-identity", "attributes").([]any) {
		a := a.(map[string]any)
		assert.Equal(t, "upsert", a["action"])
		claims[a["key"].(string)] = a["from_context"].(string)
		set = append(set, map[string]any{"key": a["key"], "action": "delete"})
	}
	// Sent at either level, every label the collector sets is deleted first,
	// so a spoofed one is replaced from the key or, if the key lacks its
	// claim, removed; so is the gateway mark, which only the gateway intake
	// sets. No other label is deleted.
	set = append(set, map[string]any{"key": "amp.span.source", "action": "delete"})
	assert.Equal(t, set, dig(t, c, "processors", "resource/drop-identity", "attributes"))
	assert.Equal(t, set, dig(t, c, "processors", "attributes/drop-identity", "actions"))
	assert.NotContains(t, fmt.Sprint(set), "agent-manager/agent-version")
	assert.Equal(t, map[string]string{
		"agent-manager/org-id": "auth.claims.org_id", "agent-manager/project-uid": "auth.claims.project_uid",
		"agent-manager/agent-uid": "auth.claims.component_uid", "agent-manager/environment-uid": "auth.claims.environment_uid",
		"agent-manager/organization": "auth.claims.organization", "agent-manager/project": "auth.claims.project",
		"agent-manager/agent": "auth.claims.agent",
	}, claims)
	conditions := fmt.Sprint(dig(t, c, "processors", "filter/no-identity", "traces", "resource"))
	for _, required := range []string{"org-id", "project-uid", "agent-uid"} {
		assert.Contains(t, conditions, `attributes["agent-manager/`+required+`"] == nil`)
	}
	assert.NotContains(t, conditions, "environment-uid", "the environment is optional")

	assert.Equal(t, map[string]any{"store": map[string]any{"endpoint": "http://store:8123", "password": "${file:/etc/otelcol-contrib/writer-password}"}},
		dig(t, c, "exporters"), "the store's exporter, and no other")
	assert.Equal(t, map[string]any{
		"receivers":  []any{"otlp"},
		"processors": []any{"resource/drop-identity", "attributes/drop-identity", "resource/agent-key-identity", "filter/no-identity", "batch"},
		"exporters":  []any{"store"},
	}, dig(t, c, "service", "pipelines", "traces"))
	assert.Equal(t, []any{"health_check", "oidc", "oidc/gateway"}, dig(t, c, "service", "extensions"))
}

// collectorConfig is the collector config Write renders for testConfig, parsed.
func collectorConfig(t *testing.T) map[string]any {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, Write(testConfig(nil), dir))
	var c map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(readFile(t, dir, filepath.Join(CollectorDir, CollectorConfigFile))), &c))
	return c
}

// The gateway span's annotations, which name its agent.
var annotations = []string{"agent-manager/project-uid", "agent-manager/agent-uid", "agent-manager/environment-uid"}

// TestCollectorGatewayIntake: the gateway intake is OTLP/gRPC on 4319 with
// its own authenticator, which accepts only the gateway controller's
// workload token; its pipeline gates on the token's workload and scope,
// takes the organization only from the token and the agent from the span's
// annotations, keeps only allowed attributes and marks the span.
func TestCollectorGatewayIntake(t *testing.T) {
	c := collectorConfig(t)

	assert.Equal(t, []any{map[string]any{
		"issuer_url": obsproto.TokenIssuer, "audience": obsproto.GatewayTokenAudience, "public_keys_file": KeysFile,
	}}, dig(t, c, "extensions", "oidc/gateway", "providers"))
	assert.Equal(t, map[string]any{"grpc": map[string]any{
		"endpoint": "0.0.0.0:4319", "auth": map[string]any{"authenticator": "oidc/gateway"}, "include_metadata": false,
	}}, dig(t, c, "receivers", "otlp/gateway", "protocols"))

	assert.Equal(t, []any{"otlp"}, dig(t, c, "service", "pipelines", "traces", "receivers"), "the agent intake takes no gateway span")
	assert.Equal(t, map[string]any{
		"receivers": []any{"otlp/gateway"},
		"processors": []any{
			"resource/drop-identity", "attributes/gateway-drop-identity", "resource/gateway-token", "filter/gateway-token",
			"resource/gateway-org", "filter/gateway-span-name", "groupbyattrs/gateway", "filter/no-identity",
			"transform/gateway-allow-list", "batch",
		},
		"exporters": []any{"store"},
	}, dig(t, c, "service", "pipelines", "traces/gateway"))

	// On each span, every label the agent intake deletes but the annotations.
	var spanDrops []any
	for _, a := range dig(t, c, "processors", "attributes/drop-identity", "actions").([]any) {
		if !slices.Contains(annotations, a.(map[string]any)["key"].(string)) {
			spanDrops = append(spanDrops, a)
		}
	}
	assert.Equal(t, spanDrops, dig(t, c, "processors", "attributes/gateway-drop-identity", "actions"))
	assert.Contains(t, fmt.Sprint(spanDrops), "amp.span.source")

	// The copies are deleted before they are set, so a sender's value never
	// stands in for a claim the token lacks, and deleted after the check.
	assert.Equal(t, []any{
		map[string]any{"key": "amp.gateway.wl", "action": "delete"},
		map[string]any{"key": "amp.gateway.scope", "action": "delete"},
		map[string]any{"key": "amp.gateway.wl", "from_context": "auth.claims.wl", "action": "upsert"},
		map[string]any{"key": "amp.gateway.scope", "from_context": "auth.claims.scope", "action": "upsert"},
	}, dig(t, c, "processors", "resource/gateway-token", "attributes"))
	assert.Equal(t, []any{
		map[string]any{"key": "amp.gateway.wl", "action": "delete"},
		map[string]any{"key": "amp.gateway.scope", "action": "delete"},
		map[string]any{"key": "agent-manager/org-id", "from_context": "auth.claims.org_id", "action": "upsert"},
	}, dig(t, c, "processors", "resource/gateway-org", "attributes"))

	assert.Equal(t, "propagate", dig(t, c, "processors", "filter/gateway-token", "error_mode"))
	gate := dig(t, c, "processors", "filter/gateway-token", "traces", "resource").([]any)
	require.Len(t, gate, 2)
	assert.Equal(t, `attributes["amp.gateway.wl"] == nil or attributes["amp.gateway.wl"] != "`+obsproto.GatewayWorkload+`"`, gate[0])
	scope := regexp.MustCompile(`^attributes\["amp\.gateway\.scope"\] == nil or not IsMatch\(attributes\["amp\.gateway\.scope"\], ("(?:[^"\\]|\\.)*")\)$`).FindStringSubmatch(gate[1].(string))
	require.NotNil(t, scope, "scope condition %q", gate[1])
	pattern, err := strconv.Unquote(scope[1])
	require.NoError(t, err)
	for s, want := range map[string]bool{
		"spans.write": true, "gateways.connect spans.write": true, "spans.write gateways.connect": true, "a spans.write b": true,
		"": false, "gateways.connect": false, "spans.writer": false, "xspans.write": false, "spansXwrite": false, "spans.write.all": false,
	} {
		assert.Equal(t, want, regexp.MustCompile(pattern).MatchString(s), "scope %q", s)
	}

	assert.Equal(t, []any{`name != "external_processing.process"`}, dig(t, c, "processors", "filter/gateway-span-name", "traces", "span"))
	keys := make([]any, 0, len(annotations))
	for _, a := range annotations {
		keys = append(keys, a)
	}
	assert.Equal(t, keys, dig(t, c, "processors", "groupbyattrs/gateway", "keys"))
	assert.Equal(t, []any{
		`keep_keys(span.attributes, ["route_name", "api_name", "api_version", "api_context", "operation_path", "http.response.status_code", "terminal.reason", "terminal.error_id"])`,
		`set(span.attributes["amp.span.source"], "gateway")`,
	}, dig(t, c, "processors", "transform/gateway-allow-list", "trace_statements"))
}

func TestNoCollectorConfigWithoutAnExporter(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(nil)
	cfg.Store.Exporter, cfg.KeysURL = nil, ""
	require.NoError(t, Write(cfg, dir))
	_, err := os.Stat(filepath.Join(dir, CollectorDir, CollectorConfigFile))
	assert.ErrorIs(t, err, fs.ErrNotExist)
	_, err = os.Stat(filepath.Join(dir, KeysDir))
	assert.ErrorIs(t, err, fs.ErrNotExist, "a keys folder with no collector to read it")

	cfg.Store.Exporter = testExporter()
	require.ErrorContains(t, Write(cfg, dir), "key set URL")
	_, err = os.Stat(filepath.Join(dir, CollectorDir, CollectorConfigFile))
	assert.ErrorIs(t, err, fs.ErrNotExist, "a collector config with no key refresher")
}

func TestWriteRefusesACollectorConfigHoldingAPassword(t *testing.T) {
	dir := t.TempDir()
	const kept = "a-kept-writer-password"
	require.NoError(t, os.MkdirAll(filepath.Join(dir, CollectorDir), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, CollectorDir, passwordFile("writer")), []byte(kept), 0o600))
	cfg := testConfig(nil)
	cfg.Store.Exporter.Config = "password: " + kept + "\n"
	err := Write(cfg, dir)
	require.ErrorContains(t, err, "holds the writer password")
	assert.NotContains(t, err.Error(), kept)
	_, err = os.Stat(filepath.Join(dir, CollectorDir, CollectorConfigFile))
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestLabelClaimsTakesPairs(t *testing.T) {
	got, err := labelClaims("agent-manager/org-id", "org_id")
	require.NoError(t, err)
	assert.Equal(t, []labelClaim{{Label: "agent-manager/org-id", Claim: "org_id"}}, got)
	_, err = labelClaims("agent-manager/org-id")
	require.Error(t, err)
}

// TestRefresherScriptQuotesItsSettings: the URL and file reach the shell as
// given, so a URL cannot run commands.
func TestRefresherScriptQuotesItsSettings(t *testing.T) {
	url := `http://amp-api:8080/jwks.json?a='b'&c=$(touch pwned)`
	script, err := RenderRefresherScript(url, KeysFile, KeysRefreshSeconds)
	require.NoError(t, err)
	var assigns []string
	for _, l := range strings.Split(string(script), "\n") {
		if strings.HasPrefix(l, "url=") || strings.HasPrefix(l, "keys=") {
			assigns = append(assigns, l)
		}
	}
	require.Len(t, assigns, 2)
	cmd := exec.Command("sh", "-c", strings.Join(assigns, "\n")+"\nprintf '%s\\n%s' \"$url\" \"$keys\"")
	cmd.Dir = t.TempDir()
	out, err := cmd.Output()
	require.NoError(t, err)
	assert.Equal(t, url+"\n"+KeysFile, string(out))
	assert.NoFileExists(t, filepath.Join(cmd.Dir, "pwned"))
	assert.Contains(t, string(script), "sleep 300")
}

// TestRefresherScript: at start the script replaces the keys file, by rename,
// with a complete key set that holds a key; anything else keeps the last good
// file and logs one line that holds none of the response.
func TestRefresherScript(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("the key refresher needs curl")
	}
	const good = `{"keys":[{"kty":"RSA","kid":"k1","n":"AQAB","e":"AQAB"}]}`
	for _, tc := range []struct {
		name, body string
		status     int
		// A Content-Length longer than body: the transfer is cut off.
		length    int
		want, log string
	}{
		{"a key set", good, http.StatusOK, 0, good, ""},
		{"an error", "secret-response-body", http.StatusServiceUnavailable, 0, "last good", "HTTP 503"},
		{"no keys", `{"error":"secret-response-body"}`, http.StatusOK, 0, "last good", "HTTP 200"},
		{"a cut-off key set", `{"keys":[{"kty":"RSA","n":"secret-response-body`, http.StatusOK, 1000, "last good", "curl exit 18"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.length > 0 {
					w.Header().Set("Content-Length", strconv.Itoa(tc.length))
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			dir := t.TempDir()
			keys := filepath.Join(dir, "jwks.json")
			require.NoError(t, os.WriteFile(keys, []byte("last good"), 0o644))
			script, err := RenderRefresherScript(srv.URL, keys, KeysRefreshSeconds)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "refresh-keys.sh"), script, 0o755))
			logFile := filepath.Join(dir, "log")
			stderr, err := os.Create(logFile)
			require.NoError(t, err)
			defer func() { _ = stderr.Close() }()
			cmd := exec.Command("sh", filepath.Join(dir, "refresh-keys.sh"))
			cmd.Stderr = stderr
			// Its own process group, so the sleep it waits in is killed too.
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			require.NoError(t, cmd.Start())
			defer func() {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				_ = cmd.Wait()
			}()
			done := func() bool {
				if tc.log == "" {
					b, _ := os.ReadFile(keys)
					return string(b) == tc.want
				}
				b, _ := os.ReadFile(logFile)
				return bytes.Contains(b, []byte("\n"))
			}
			require.Eventually(t, done, 10*time.Second, 50*time.Millisecond)

			b, err := os.ReadFile(keys)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(b))
			assert.NoFileExists(t, keys+".tmp")
			log, err := os.ReadFile(logFile)
			require.NoError(t, err)
			if tc.log == "" {
				assert.Empty(t, string(log))
				return
			}
			assert.Equal(t, 1, strings.Count(string(log), "\n"), "one line")
			assert.Contains(t, string(log), tc.log)
			assert.NotContains(t, string(log), "secret-response-body")
		})
	}
}
