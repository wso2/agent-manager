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
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/initfiles"
)

// logins are two logins observability-controller reads, one the schema step
// reads and one the collector reads.
var logins = []Login{
	{Name: "migrator", Dir: MigrateDir},
	{Name: "reader", Dir: ControllerDir},
	{Name: "cleaner", Dir: ControllerDir},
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
		MigrateDir: {"store.url": "http://store:8123", "store.migrator_user": "amp_migrator"},
	}}
}

// testConfig is testStore with owners and the collector's keys URL.
func testConfig(owners map[string]*initfiles.Owner) Config {
	return Config{Store: testStore(), Owners: owners, KeysURL: DefaultKeysURL}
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

// TestRunnerTokenIsMadeOnceAndKeptInBothFolders: init makes the runner token once, mode 0600, the same in
// observability-controller's folder and in the runners', and in no other file; a rerun keeps it, a deleted copy in the
// runners' folder comes back, and deleting both files makes a new one.
func TestRunnerTokenIsMadeOnceAndKeptInBothFolders(t *testing.T) {
	owners, gids := distinctOwners(t)
	dir := t.TempDir()
	cfg := testConfig(owners)
	require.NoError(t, Write(cfg, dir))
	files := []string{filepath.Join(ControllerDir, RunnerTokenName), filepath.Join(RunnerDir, RunnerTokenName)}
	token := readFile(t, dir, files[0])
	assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]{64}$`), token)
	var holders []string
	require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err == nil && bytes.Contains(b, []byte(token)) {
			rel, _ := filepath.Rel(dir, path)
			holders = append(holders, rel)
		}
		return err
	}))
	assert.ElementsMatch(t, files, holders, "files holding the runner token")
	for i, d := range []string{ControllerDir, RunnerDir} {
		info, err := os.Stat(filepath.Join(dir, files[i]))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), files[i])
		if owners != nil {
			assert.Equal(t, gids[d], gidOf(t, filepath.Join(dir, files[i])), "%s's group", files[i])
		}
	}

	require.NoError(t, Write(cfg, dir))
	assert.Equal(t, token, readFile(t, dir, files[0]), "a rerun replaced the runner token")
	assert.Equal(t, token, readFile(t, dir, files[1]), "a rerun replaced the runners' copy")

	require.NoError(t, os.Remove(filepath.Join(dir, files[1])))
	require.NoError(t, Write(cfg, dir))
	assert.Equal(t, token, readFile(t, dir, files[1]), "the runners' copy did not come back the same")

	for _, f := range files {
		require.NoError(t, os.Remove(filepath.Join(dir, f)))
	}
	require.NoError(t, Write(cfg, dir))
	renewed := readFile(t, dir, files[0])
	assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]{64}$`), renewed)
	assert.NotEqual(t, token, renewed, "deleting both files kept the old token")
	assert.Equal(t, renewed, readFile(t, dir, files[1]))

	require.NoError(t, os.WriteFile(filepath.Join(dir, files[0]), []byte("\n"), 0o600))
	err := Write(cfg, dir)
	require.Error(t, err, "a blank runner token was kept")
	assert.Contains(t, err.Error(), RunnerTokenName)
}

func TestWriteWritesEachFoldersSettings(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(nil)
	require.NoError(t, Write(cfg, dir))
	// Nested under each key's section, as observability.yaml is written.
	var got map[string]map[string]string
	require.NoError(t, yaml.Unmarshal([]byte(readFile(t, dir, filepath.Join(MigrateDir, SettingsFile))), &got))
	assert.Equal(t, map[string]map[string]string{"store": {"url": "http://store:8123", "migrator_user": "amp_migrator"}}, got)
	_, err := os.Stat(filepath.Join(dir, ControllerDir, SettingsFile))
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
		require.ErrorContains(t, err, "is not observability-controller's or the schema step's folder", d)
	}
}

func TestWriteRefusesABlankPassword(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ControllerDir), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ControllerDir, passwordFile("reader")), []byte("\n"), 0o600))
	err := Write(Config{Store: Store{Logins: logins}}, dir)
	require.ErrorContains(t, err, "controller/reader-password is blank; delete it")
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
	cfg.KeysURL = `https://controller.example:8443/keys?a="b"`
	require.NoError(t, Write(cfg, dir))
	var c map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(readFile(t, dir, filepath.Join(CollectorDir, CollectorConfigFile))), &c))

	// Agent keys are observability-controller's, from its keys URL: no keys file,
	// no discovery.
	assert.Equal(t, []any{map[string]any{
		"issuer_url": obsproto.KeyIssuer, "audience": obsproto.AgentKeyAudience, "jwks_url": cfg.KeysURL,
	}}, dig(t, c, "extensions", "oidc", "providers"))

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
	for _, label := range []string{"agent-manager/gateway-id", "agent-manager/gateway-key-id", store.AttrSpanSource} {
		set = append(set, map[string]any{"key": label, "action": "delete"})
	}
	// Sent at either level, every label the collector sets, the gateway's
	// labels and the gateway mark are deleted first, so a spoofed one is
	// replaced from the key or, if the key lacks its claim, removed; no other
	// label is deleted.
	assert.Equal(t, set, dig(t, c, "processors", "resource/drop-identity", "attributes"))
	assert.Equal(t, set, dig(t, c, "processors", "attributes/drop-identity", "actions"))
	assert.NotContains(t, fmt.Sprint(set), "agent-manager/agent-version")
	assert.Equal(t, map[string]string{
		"agent-manager/org-id": "auth.claims.org_id", "agent-manager/project-uid": "auth.claims.project_uid",
		"agent-manager/agent-uid": "auth.claims.agent_uid", "agent-manager/environment-uid": "auth.claims.environment_uid",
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

// takes reports whether a collector provider entry takes a key of this issuer
// and audience: both must match, and a key with no audience passes only an
// entry that ignores it.
func takes(provider any, issuer string, audience ...string) bool {
	p := provider.(map[string]any)
	if p["issuer_url"] != issuer {
		return false
	}
	if p["ignore_audience"] == true {
		return true
	}
	want, _ := p["audience"].(string)
	return want != "" && slices.Contains(audience, want)
}

// TestCollectorChecksEachKeysAudience: the agent port takes a span key only
// with the span key audience and the gateway port a gateway key only with the
// gateway's, so a key with the right issuer and no audience, or the other
// port's, is refused.
func TestCollectorChecksEachKeysAudience(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, Write(testConfig(nil), dir))
	var c map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(readFile(t, dir, filepath.Join(CollectorDir, CollectorConfigFile))), &c))
	agents := dig(t, c, "extensions", "oidc", "providers").([]any)
	gateways := dig(t, c, "extensions", "oidc/gateway", "providers").([]any)
	require.Len(t, agents, 1)
	require.Len(t, gateways, 1)
	agent, gateway := agents[0], gateways[0]
	assert.NotContains(t, agent, "ignore_audience")
	assert.NotContains(t, gateway, "ignore_audience")

	assert.True(t, takes(agent, obsproto.KeyIssuer, obsproto.AgentKeyAudience))
	assert.False(t, takes(agent, obsproto.KeyIssuer), "a span key with no audience")
	assert.False(t, takes(agent, obsproto.KeyIssuer, obsproto.GatewayKeyAudience), "a span key with the gateway audience")
	assert.False(t, takes(agent, obsproto.KeyIssuer, obsproto.GatewayKeyAudience), "a gateway key on the agent port")

	assert.True(t, takes(gateway, obsproto.KeyIssuer, obsproto.GatewayKeyAudience))
	assert.False(t, takes(gateway, obsproto.KeyIssuer), "a gateway key with no audience")
	assert.False(t, takes(gateway, obsproto.KeyIssuer, obsproto.AgentKeyAudience), "a gateway key with the span key audience")
	assert.False(t, takes(gateway, obsproto.KeyIssuer, obsproto.AgentKeyAudience), "a span key on the gateway port")
}

// TestCollectorGatewayIntake: port 4319 takes gateway keys alone, checked
// against the same keys URL as agent keys with an exact issuer and audience,
// so neither port takes the other's keys, and keeps only the gateway's top
// span with its allowed attributes.
func TestCollectorGatewayIntake(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(nil)
	require.NoError(t, Write(cfg, dir))
	var c map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(readFile(t, dir, filepath.Join(CollectorDir, CollectorConfigFile))), &c))
	assert.Equal(t, []any{"health_check", "oidc", "oidc/gateway"}, dig(t, c, "service", "extensions"))

	assert.Equal(t, []any{map[string]any{
		"issuer_url": obsproto.KeyIssuer, "audience": obsproto.GatewayKeyAudience, "jwks_url": cfg.KeysURL,
	}}, dig(t, c, "extensions", "oidc/gateway", "providers"))
	assert.Equal(t, []any{map[string]any{
		"issuer_url": obsproto.KeyIssuer, "audience": obsproto.AgentKeyAudience, "jwks_url": cfg.KeysURL,
	}}, dig(t, c, "extensions", "oidc", "providers"))
	assert.NotEqual(t, obsproto.AgentKeyAudience, obsproto.GatewayKeyAudience)
	assert.Equal(t, map[string]any{"authenticator": "oidc"}, dig(t, c, "receivers", "otlp", "protocols", "http", "auth"))

	protocols := dig(t, c, "receivers", "otlp/gateway", "protocols").(map[string]any)
	require.Len(t, protocols, 1, "only OTLP over gRPC")
	grpc := protocols["grpc"].(map[string]any)
	assert.Equal(t, "0.0.0.0:4319", grpc["endpoint"])
	assert.Equal(t, map[string]any{"authenticator": "oidc/gateway"}, grpc["auth"])
	assert.Equal(t, false, grpc["include_metadata"])

	// The organization, the gateway and the key come from the gateway key
	// alone; no agent is set.
	assert.Equal(t, []any{
		map[string]any{"key": "agent-manager/org-id", "from_context": "auth.claims.org_id", "action": "upsert"},
		map[string]any{"key": "agent-manager/gateway-id", "from_context": "auth.claims.sub", "action": "upsert"},
		map[string]any{"key": "agent-manager/gateway-key-id", "from_context": "auth.claims.jti", "action": "upsert"},
	}, dig(t, c, "processors", "resource/gateway-identity", "attributes"))
	assert.Contains(t, fmt.Sprint(dig(t, c, "processors", "filter/gateway-no-org", "traces", "resource")), `attributes["agent-manager/org-id"] == nil`)
	assert.Equal(t, []any{`name != "external_processing.process"`}, dig(t, c, "processors", "filter/gateway-top-span", "traces", "span"))
	assert.Equal(t, []any{"true"}, dig(t, c, "processors", "filter/gateway-top-span", "traces", "spanevent"), "span events are dropped")
	statements := dig(t, c, "processors", "transform/gateway-allow-list", "trace_statements").([]any)
	require.Len(t, statements, 4)
	assert.True(t, strings.HasPrefix(statements[0].(string), "keep_keys(span.attributes, "))
	assert.NotContains(t, statements[0], "header")
	assert.Equal(t, `set(span.status.message, "")`, statements[1])
	assert.Equal(t, `keep_keys(resource.attributes, ["service.name", "service.version", "agent-manager/org-id", "agent-manager/gateway-id", "agent-manager/gateway-key-id"])`, statements[2])
	assert.Equal(t, `set(span.attributes["agent-manager/span-source"], "gateway")`, statements[3])

	assert.Equal(t, map[string]any{
		"receivers": []any{"otlp/gateway"},
		"processors": []any{
			"resource/drop-identity", "attributes/drop-identity", "resource/gateway-identity", "filter/gateway-no-org",
			"filter/gateway-top-span", "transform/gateway-allow-list", "batch",
		},
		"exporters": []any{"store"},
	}, dig(t, c, "service", "pipelines", "traces/gateway"))
	// Only the gateway pipeline sets the mark.
	assert.NotContains(t, fmt.Sprint(dig(t, c, "service", "pipelines", "traces")), "gateway")
}

// TestNoCollectorConfigWithoutAnExporter: with no exporter there is no
// collector config.
func TestNoCollectorConfigWithoutAnExporter(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(nil)
	cfg.Store.Exporter = nil
	require.NoError(t, Write(cfg, dir))
	_, err := os.Stat(filepath.Join(dir, CollectorDir, CollectorConfigFile))
	assert.ErrorIs(t, err, fs.ErrNotExist)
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
