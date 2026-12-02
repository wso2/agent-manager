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

// Command amp-observability is the observability module's data plane: the
// part that touches span content, which runs outside amp. It reads its own
// settings, never amp's.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsinit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/backends"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/initfiles"
)

const usage = `usage: amp-observability <command> [--config FILE]

Commands:
  init DIR   write the data plane's files into DIR, one folder per reader
  migrate    apply the trace store's schema
  serve      run observability-query, which serves traces to read tokens

Settings come from --config, a YAML file of keys and values, and from
MODULE_OBSERVABILITY_<KEY> or MODULE_OBSERVABILITY_<KEY>_FILE, which win.
Passwords never go in the settings file.
`

// migrateTimeout bounds one migration.
const migrateTimeout = 5 * time.Minute

// errUsage is a command line amp-observability doesn't take.
var errUsage = errors.New("usage")

// stderr takes the commands' warnings.
var stderr io.Writer = os.Stderr

// warn writes one warning to stderr.
func warn(msg string) { _, _ = fmt.Fprintln(stderr, "observability: warning: "+msg) }

// unencrypted is b's warning that its settings send the store's passwords
// unencrypted, or "".
func unencrypted(b *backends.Backend, config func(string) string) string {
	if b.Unencrypted == nil {
		return ""
	}
	return b.Unencrypted(config)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	switch {
	case errors.Is(err, errUsage):
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run runs one command.
func run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	cmd, rest := args[0], args[1:]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configFile := fs.String("config", "", "")
	if err := parseArgs(fs, rest); err != nil {
		return errUsage
	}
	switch cmd {
	case "init":
		if fs.NArg() != 1 || fs.Arg(0) == "" {
			return errUsage
		}
		config, err := loadSettings(*configFile, settings())
		if err != nil {
			return err
		}
		return initDir(fs.Arg(0), config)
	case "migrate":
		if fs.NArg() != 0 {
			return errUsage
		}
		config, err := loadSettings(*configFile, settings())
		if err != nil {
			return err
		}
		return migrate(ctx, stdout, config)
	case "serve":
		if fs.NArg() != 0 {
			return errUsage
		}
		config, err := loadSettings(*configFile, settings())
		if err != nil {
			return err
		}
		return serve(ctx, config, slog.New(slog.NewJSONHandler(stdout, nil)))
	default:
		return errUsage
	}
}

// parseArgs parses fs's flags wherever they are in args, before or after
// the positional arguments, which it leaves as fs.Args().
func parseArgs(fs *flag.FlagSet, args []string) error {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	return fs.Parse(append([]string{"--"}, pos...))
}

// initDir writes the configured store's files into dir.
func initDir(dir string, config func(string) string) error {
	b := backends.Pick(config)
	if b == nil {
		return fmt.Errorf("observability: no trace store configured: set %s", backends.Keys())
	}
	if w := unencrypted(b, config); w != "" {
		warn(w)
	}
	owners, err := fileOwners(config)
	if err != nil {
		return err
	}
	var s obsinit.Store
	if b.Init != nil {
		if s, err = b.Init(config); err != nil {
			return err
		}
	}
	if s.Settings == nil {
		s.Settings = map[string]map[string]string{}
	}
	if s.Settings[obsinit.QueryDir] == nil {
		s.Settings[obsinit.QueryDir] = map[string]string{}
	}
	for _, q := range serveSettings {
		if v := cmp.Or(config(q.Key), q.Default); v != "" {
			s.Settings[obsinit.QueryDir][q.Key] = v
		}
	}
	cfg := obsinit.Config{
		Store: s, Owners: owners,
		AgentKeyIssuer: cmp.Or(config("collector.agent-key-issuer"), obsinit.DefaultAgentKeyIssuer),
		KeysURL:        config("refresher.jwks-url"),
	}
	if s.Exporter != nil {
		if err := checkKeysURL(cfg.KeysURL); err != nil {
			return err
		}
		if u, _ := url.Parse(cfg.KeysURL); u.Scheme == "http" {
			warn("the key set is fetched unencrypted (" + backends.EnvName("refresher.jwks-url") + " is http); use https beyond a private network")
		}
	}
	if err := obsinit.Write(cfg, dir); err != nil {
		return fmt.Errorf("observability: %w", err)
	}
	return nil
}

// checkKeysURL refuses a key set URL that is not absolute http(s), or that
// holds a login or fragment; the URL is not printed.
func checkKeysURL(raw string) error {
	u, err := url.Parse(raw)
	if raw == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("observability: %s must be set, for the collector's keys, to an http(s) URL with no login or fragment", backends.EnvName("refresher.jwks-url"))
	}
	return nil
}

// fileOwners are the owners of each reader's folder, from the file-owner settings.
func fileOwners(config func(string) string) (map[string]*initfiles.Owner, error) {
	owners := map[string]*initfiles.Owner{}
	var errs []error
	for _, f := range []struct{ dir, key string }{
		{obsinit.QueryDir, "query.file-owner"},
		{obsinit.MigrateDir, "migrate.file-owner"},
		{obsinit.StoreDir, "store.file-owner"},
		{obsinit.CollectorDir, "collector.file-owner"},
	} {
		o, err := initfiles.ParseOwner(config(f.key))
		if err != nil {
			errs = append(errs, fmt.Errorf("observability: %s: %w", backends.EnvName(f.key), err))
		}
		owners[f.dir] = o
	}
	return owners, errors.Join(errs...)
}

// migrate applies the configured store's schema and says what it did.
func migrate(ctx context.Context, stdout io.Writer, config func(string) string) error {
	b := backends.Pick(config)
	if b == nil {
		return fmt.Errorf("observability: no trace store configured: set %s", backends.Keys())
	}
	if w := unencrypted(b, config); w != "" {
		warn(w)
	}
	if b.Migrator == nil {
		_, err := fmt.Fprintf(stdout, "observability: the %s store has no schema to apply\n", b.Name)
		return err
	}
	s, err := b.Migrator(config)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, migrateTimeout)
	defer cancel()
	res, err := store.Migrate(ctx, s)
	if err != nil {
		return fmt.Errorf("observability: %w", err)
	}
	_, err = fmt.Fprintf(stdout, "observability: %s schema: applied %d of %d files\n", b.Name, res.Applied, res.Total)
	return err
}
