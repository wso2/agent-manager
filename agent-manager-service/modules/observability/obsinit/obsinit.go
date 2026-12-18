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
	// ControllerDir is observability-controller's: the passwords of the
	// store logins it reads and deletes spans with, and its settings.
	ControllerDir = "controller"
	// MigrateDir is the schema step's: the password of the store login it
	// migrates with, and its settings.
	MigrateDir = "migrate"
	// StoreDir is the trace store's. It never holds a password.
	StoreDir = "store"
	// CollectorDir is the OTel collector's: its config and the password of
	// its login.
	CollectorDir = "collector"
	// RunnerDir is the evaluation runners': their copy of the runner token.
	RunnerDir = "runner"
)

// privateDirs are the folders only their owner may open.
var privateDirs = []string{ControllerDir, MigrateDir, StoreDir, CollectorDir, RunnerDir}

// RunnerTokenName is the runner token's file in ControllerDir and in RunnerDir. Every call to observability-controller's
// runner port carries the token.
const RunnerTokenName = "runner-token"

// RunnerTokenFile is where observability-controller reads the runner token unless configured: in its folder as Compose
// mounts it.
const RunnerTokenFile = "/amp/controller/" + RunnerTokenName

// SigningKeyFile is observability-controller's private signing key, in the
// signing folder its image makes for the user Compose runs it as; init never
// mounts that folder.
const SigningKeyFile = "/amp/signing/signing-key.pem"

// EncryptionKeyFile is where observability-controller keeps the key that encrypts the secrets in its own database, unless
// configured: beside the signing key, in the folder only it mounts.
const EncryptionKeyFile = "/amp/signing/encryption-key"

// DatabaseFile is observability-controller's own SQLite database, unless configured: in a folder its image makes for its
// user, where Compose mounts a volume only it has.
const DatabaseFile = "/amp/data/observability.db"

// DefaultKeysURL is where the collector reads observability-controller's public
// keys unless configured: its service name in Compose.
const DefaultKeysURL = "http://observability-controller:8080" + obsproto.PathKeys

// CollectorMount is where the collector mounts CollectorDir; its image reads
// CollectorConfigFile there.
const CollectorMount = "/etc/otelcol-contrib"

// CollectorConfigFile is the collector's config in CollectorDir.
const CollectorConfigFile = "config.yaml"

//go:embed templates/otel-collector.yaml
var collectorTemplate string

// SettingsFile is a command's settings in its folder, read with
// `amp-observability <command> --config <folder>/settings.yaml`.
const SettingsFile = "settings.yaml"

// Login is a store login whose password Write generates once and keeps.
type Login struct {
	// Name names the password's file, <Name>-password.
	Name string
	// Dir is the folder of the password's one reader: ControllerDir, MigrateDir or CollectorDir.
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
	// collector config is written.
	Exporter *Exporter
	// Settings are the settings files' values, by folder (ControllerDir or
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
	// KeysURL is observability-controller's public keys as the collector
	// reaches them, which agent keys and gateway keys are checked against.
	KeysURL string
}

// Write writes the files into dir, each mode 0600 in a folder only its owner
// may open: each login's password, generated on the first run and kept
// afterwards, only into its reader's folder, the runner token, the store's
// users and setup files, the settings files and the collector's config.
func Write(cfg Config, dir string) error {
	for _, d := range privateDirs {
		if err := privateDir(filepath.Join(dir, d), cfg.Owners[d]); err != nil {
			return err
		}
	}
	if err := writeRunnerToken(cfg, dir); err != nil {
		return fmt.Errorf("runner token: %w", err)
	}
	passwords := map[string]string{}
	for _, l := range cfg.Store.Logins {
		if l.Dir != ControllerDir && l.Dir != MigrateDir && l.Dir != CollectorDir {
			return fmt.Errorf("%s login: %q is not observability-controller's, the schema step's or the collector's folder", l.Name, l.Dir)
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
		if d != ControllerDir && d != MigrateDir {
			return fmt.Errorf("settings: %q is not observability-controller's or the schema step's folder", d)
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
	return initfiles.WriteFile(filepath.Join(dir, CollectorDir, CollectorConfigFile), content, 0o600, cfg.Owners[CollectorDir])
}

// writeRunnerToken writes the runner token: generated on the first run into observability-controller's folder and kept
// afterwards, and copied from there into the runners' folder on every run. Deleting both files makes a new one.
func writeRunnerToken(cfg Config, dir string) error {
	token, err := initfiles.WriteOnce(filepath.Join(dir, ControllerDir, RunnerTokenName), 0o600, cfg.Owners[ControllerDir], newPassword)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(token)) == "" {
		return fmt.Errorf("%s is blank; delete it to have a new one generated", filepath.Join(ControllerDir, RunnerTokenName))
	}
	return initfiles.WriteFile(filepath.Join(dir, RunnerDir, RunnerTokenName), token, 0o600, cfg.Owners[RunnerDir])
}

// RenderCollectorConfig renders the collector's config for cfg.Store.Exporter.
func RenderCollectorConfig(cfg Config) ([]byte, error) {
	if cfg.KeysURL == "" {
		return nil, errors.New("the collector needs observability-controller's keys URL")
	}
	return render(CollectorConfigFile, collectorTemplate, cfg)
}

// render executes the template text on data.
func render(name, text string, data any) ([]byte, error) {
	tmpl, err := template.New(name).Option("missingkey=error").Funcs(template.FuncMap{
		"q": initfiles.Quote, "indent": indent, "labelClaims": labelClaims,
		"keyIssuer":        func() string { return obsproto.KeyIssuer },
		"agentKeyAudience": func() string { return obsproto.AgentKeyAudience },
		"gateway":          func() gatewayKey { return gatewayKeySpec },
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

// gatewayKey is the gateway key the collector's port 4319 accepts and the
// span attribute that marks a gateway span.
type gatewayKey struct{ Issuer, Audience, Mark string }

// gatewayKeySpec is the gateway key observability-controller signs.
var gatewayKeySpec = gatewayKey{
	Issuer: obsproto.KeyIssuer, Audience: obsproto.GatewayKeyAudience, Mark: store.AttrSpanSource,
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

// renderSettings writes a settings file as observability.yaml is written:
// each dotted key nested under its section.
func renderSettings(settings map[string]string) ([]byte, error) {
	nested := map[string]any{}
	for k, v := range settings {
		section, name, ok := strings.Cut(k, ".")
		if !ok {
			nested[k] = v
			continue
		}
		names, _ := nested[section].(map[string]string)
		if names == nil {
			names = map[string]string{}
			nested[section] = names
		}
		names[name] = v
	}
	var body bytes.Buffer
	body.WriteString("# Written by amp-observability init. No passwords.\n")
	enc := yaml.NewEncoder(&body)
	enc.SetIndent(2)
	if err := enc.Encode(nested); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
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
