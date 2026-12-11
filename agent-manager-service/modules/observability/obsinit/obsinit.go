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

// Package obsinit writes the observability data plane's files at
// "amp-observability init".
package obsinit

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/initfiles"
)

// The output directory has one folder per reader. Each holds only what that
// reader needs and is given to its uid, so each can be a volume of its own.
const (
	// QueryDir is observability-query's: the passwords of the store logins
	// it reads and deletes spans with, and its settings.
	QueryDir = "query"
	// MigrateDir is the schema step's: the password of the store login it
	// migrates with, and its settings.
	MigrateDir = "migrate"
	// StoreDir is the trace store's. It never holds a password.
	StoreDir = "store"
	// CollectorDir is the OTel collector's: its config and the password of
	// its login.
	CollectorDir = "collector"
	// RefresherDir is the key refresher's: its script.
	RefresherDir = "refresher"
	// KeysDir is the public keys file's, which only the key refresher writes:
	// Write leaves it empty, given the collector's owner, the user the
	// refresher runs as. The collector and observability-query read it.
	KeysDir = "keys"
)

// privateDirs are the folders only their owner may open.
var privateDirs = []string{QueryDir, MigrateDir, StoreDir, CollectorDir}

// RefresherScript is the key refresher's script in RefresherDir.
const RefresherScript = "refresh-keys.sh"

// KeysFile is the public keys file the key refresher writes, where every
// container that reads it mounts the keys folder.
const KeysFile = "/amp/keys/jwks.json"

// GatewayKeysFile is the gateways' public keys file, which the AI Gateway
// module writes and the collector mounts read-only.
const GatewayKeysFile = "/amp/gateway-keys/jwks.json"

// KeysRefreshSeconds is how often the key refresher fetches the core's key
// set, the AI gateway's key cache time.
const KeysRefreshSeconds = 300

// CollectorMount is where the collector mounts CollectorDir; its image reads
// CollectorConfigFile there.
const CollectorMount = "/etc/otelcol-contrib"

// CollectorConfigFile is the collector's config in CollectorDir.
const CollectorConfigFile = "config.yaml"

// DefaultAgentKeyIssuer is the core's agent key issuer unless configured.
const DefaultAgentKeyIssuer = "agent-manager-service"

//go:embed templates/otel-collector.yaml
var collectorTemplate string

//go:embed templates/refresh-keys.sh
var refresherTemplate string

// SettingsFile is a command's settings in its folder, read with
// `amp-observability <command> --config <folder>/settings.yaml`.
const SettingsFile = "settings.yaml"

// Login is a store login whose password Write generates once and keeps.
type Login struct {
	// Name names the password's file, <Name>-password.
	Name string
	// Dir is the folder of the password's one reader: QueryDir, MigrateDir or CollectorDir.
	Dir string
}

// Store is what the trace store needs written; every part is optional.
type Store struct {
	Logins []Login
	// UsersFile is the store's own list of its logins.
	UsersFile *UsersFile
	// SetupFile creates the same logins on a store the operator runs, applied
	// by its admin.
	SetupFile *UsersFile
	// Exporter is the collector's exporter for the store; without one no
	// collector config, refresher script or keys folder is written.
	Exporter *Exporter
	// Settings are the settings files' values, by folder (QueryDir or
	// MigrateDir) and key. None may be a password.
	Settings map[string]map[string]string
}

// Exporter is the collector's exporter for the store.
type Exporter struct {
	// ID is its id in the collector config, the exporter's type.
	ID string
	// Config is its settings, a YAML mapping; it names passwords only by their
	// file (CollectorPasswordFile).
	Config string
}

// UsersFile is a store's users file or setup file, rendered from its
// logins' passwords.
type UsersFile struct {
	// Name is its file name in StoreDir.
	Name string
	// Render renders it from the passwords by login name; it must not hold
	// any of them.
	Render func(passwords map[string]string) ([]byte, error)
}

// Config is everything the files depend on.
type Config struct {
	Store Store
	// Owners are the owners of each folder and its files; a folder with none
	// is left as created.
	Owners map[string]*initfiles.Owner
	// AgentKeyIssuer is the issuer of the agent keys the collector accepts.
	AgentKeyIssuer string
	// KeysURL is the core's public key set, as the key refresher fetches it.
	KeysURL string
}

// Write writes the files into dir, each mode 0600 in a folder only its owner
// may open: each login's password, generated on the first run and kept
// afterwards, only into its reader's folder, the store's users and setup
// files, the settings files and the collector's config; and, mode 0755, the key
// refresher's script. It creates the keys folder but never writes in it.
func Write(cfg Config, dir string) error {
	for _, d := range privateDirs {
		if err := privateDir(filepath.Join(dir, d), cfg.Owners[d]); err != nil {
			return err
		}
	}
	passwords := map[string]string{}
	for _, l := range cfg.Store.Logins {
		if l.Dir != QueryDir && l.Dir != MigrateDir && l.Dir != CollectorDir {
			return fmt.Errorf("%s login: %q is not observability-query's, the schema step's or the collector's folder", l.Name, l.Dir)
		}
		p, err := initfiles.WriteOnce(filepath.Join(dir, l.Dir, passwordFile(l.Name)), 0o600, cfg.Owners[l.Dir], newPassword)
		if err != nil {
			return fmt.Errorf("%s password: %w", l.Name, err)
		}
		// As a _FILE setting is read.
		passwords[l.Name] = strings.TrimRight(string(p), "\r\n")
		if passwords[l.Name] == "" {
			return fmt.Errorf("%s password: %s is blank; delete it to have a new one generated", l.Name, filepath.Join(l.Dir, passwordFile(l.Name)))
		}
	}
	for _, u := range []*UsersFile{cfg.Store.UsersFile, cfg.Store.SetupFile} {
		if u == nil {
			continue
		}
		content, err := u.Render(passwords)
		if err != nil {
			return fmt.Errorf("%s: %w", u.Name, err)
		}
		if err := holdsNone(content, passwords); err != nil {
			return fmt.Errorf("%s: %w", u.Name, err)
		}
		if err := initfiles.WriteFile(filepath.Join(dir, StoreDir, u.Name), content, 0o600, cfg.Owners[StoreDir]); err != nil {
			return err
		}
	}
	for _, d := range slices.Sorted(maps.Keys(cfg.Store.Settings)) {
		if d != QueryDir && d != MigrateDir {
			return fmt.Errorf("settings: %q is not observability-query's or the schema step's folder", d)
		}
		content, err := renderSettings(cfg.Store.Settings[d])
		if err != nil {
			return err
		}
		if err := holdsNone(content, passwords); err != nil {
			return fmt.Errorf("%s: %w", filepath.Join(d, SettingsFile), err)
		}
		if err := initfiles.WriteFile(filepath.Join(dir, d, SettingsFile), content, 0o600, cfg.Owners[d]); err != nil {
			return err
		}
	}
	if cfg.Store.Exporter == nil {
		return nil
	}
	content, err := RenderCollectorConfig(cfg)
	if err != nil {
		return err
	}
	if err := holdsNone(content, passwords); err != nil {
		return fmt.Errorf("%s: %w", CollectorConfigFile, err)
	}
	script, err := RenderRefresherScript(cfg.KeysURL, KeysFile, KeysRefreshSeconds)
	if err != nil {
		return err
	}
	if err := initfiles.WriteFile(filepath.Join(dir, CollectorDir, CollectorConfigFile), content, 0o600, cfg.Owners[CollectorDir]); err != nil {
		return err
	}
	if err := initfiles.WriteFile(filepath.Join(dir, RefresherDir, RefresherScript), script, 0o755, cfg.Owners[RefresherDir]); err != nil {
		return err
	}
	return initfiles.ChownDir(filepath.Join(dir, KeysDir), cfg.Owners[CollectorDir])
}

// RenderCollectorConfig renders the collector's config for cfg.Store.Exporter.
func RenderCollectorConfig(cfg Config) ([]byte, error) {
	if cfg.AgentKeyIssuer == "" {
		return nil, errors.New("the collector needs the agent key issuer")
	}
	return render(CollectorConfigFile, collectorTemplate, cfg)
}

// RenderRefresherScript renders the key refresher's script: it fetches url
// every seconds and keeps file a copy of the last good key set.
func RenderRefresherScript(url, file string, seconds int) ([]byte, error) {
	if url == "" {
		return nil, errors.New("the key refresher needs the key set URL")
	}
	return render(RefresherScript, refresherTemplate, struct {
		URL, File string
		Seconds   int
	}{url, file, seconds})
}

// render executes the template text on data.
func render(name, text string, data any) ([]byte, error) {
	tmpl, err := template.New(name).Option("missingkey=error").Funcs(template.FuncMap{
		"q": initfiles.Quote, "shq": shellQuote, "indent": indent, "labelClaims": labelClaims,
		"keysFile": func() string { return KeysFile },
		"gateway":  func() gatewayKey { return gatewayKeySpec },
	}).Parse(text)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("render %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

// gatewayKey is the gateway key the collector's port 4319 accepts, the file
// it is checked against, and the span attribute that marks a gateway span.
type gatewayKey struct{ Issuer, Audience, KeysFile, Mark string }

// gatewayKeySpec is the AI Gateway module's gateway key.
var gatewayKeySpec = gatewayKey{
	Issuer: obsproto.GatewayKeyIssuer, Audience: obsproto.GatewayKeyAudience,
	KeysFile: GatewayKeysFile, Mark: store.AttrSpanSource,
}

// shellQuote quotes s as one POSIX shell word.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// labelClaim is a label the collector sets and the agent key claim it is set
// from.
type labelClaim struct{ Label, Claim string }

// labelClaims pairs its arguments: label, claim, label, claim and so on.
func labelClaims(pairs ...string) ([]labelClaim, error) {
	if len(pairs)%2 != 0 {
		return nil, errors.New("labelClaims takes label and claim pairs")
	}
	out := make([]labelClaim, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, labelClaim{Label: pairs[i], Claim: pairs[i+1]})
	}
	return out, nil
}

// indent prefixes each line of s with n spaces.
func indent(n int, s string) string {
	pad := strings.Repeat(" ", n)
	lines := strings.SplitAfter(s, "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			lines[i] = pad + l
		}
	}
	return strings.Join(lines, "")
}

// CollectorPasswordFile is where the collector reads a login's password.
func CollectorPasswordFile(login string) string {
	return path.Join(CollectorMount, passwordFile(login))
}

// privateDir creates dir, gives it to the owner, and lets only the owner open it.
func privateDir(dir string, o *initfiles.Owner) error {
	if err := initfiles.ChownDir(dir, o); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// renderSettings writes a settings file: one key per setting.
func renderSettings(settings map[string]string) ([]byte, error) {
	body, err := yaml.Marshal(settings)
	if err != nil {
		return nil, err
	}
	return append([]byte("# Written by amp-observability init. No passwords.\n"), body...), nil
}

// holdsNone refuses content that holds one of the passwords.
func holdsNone(content []byte, passwords map[string]string) error {
	for name, p := range passwords {
		if bytes.Contains(content, []byte(p)) {
			return fmt.Errorf("holds the %s password", name)
		}
	}
	return nil
}

// passwordFile is the file name of a login's password.
func passwordFile(name string) string { return name + "-password" }

// newPassword is 32 random bytes, hex encoded.
func newPassword() ([]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return []byte(hex.EncodeToString(b)), nil
}
