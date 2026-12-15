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
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsinit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/backends"
)

// defaultListen is observability-query's address unless configured.
const defaultListen = ":8080"

// fileLoginIssuer and fileLoginAudience are in the tokens amp-api gives users
// who sign in with file login.
const (
	fileLoginIssuer   = "amp-file-auth"
	fileLoginAudience = "urn:wso2:amp"
)

// listen opens observability-query's listener; tests hand in one already open.
var listen = net.Listen

const (
	// schemaCheckTimeout bounds the check that the schema was applied.
	schemaCheckTimeout = 10 * time.Second
	// shutdownTimeout is how long requests in flight get on shutdown.
	shutdownTimeout = 10 * time.Second
	// maxHeaderBytes caps a request's headers; a token is at most 16 KiB.
	maxHeaderBytes = 32 << 10
)

// serve runs observability-query until ctx ends. It refuses to start while
// the store's schema is behind this build. It serves at once from a good keys
// file; without one it listens only once the core's keys are downloaded.
// While the module is off, agent keys and reads are refused.
func serve(ctx context.Context, config func(string) string, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	config, err := coreHostDefaults(config)
	if err != nil {
		return err
	}
	b := backends.Pick(config)
	if b == nil {
		return fmt.Errorf("observability: no trace store configured: set %s", backends.Keys())
	}
	if w := unencrypted(b, config); w != "" {
		log.Warn("observability-query: " + w)
	}
	if b.Open == nil {
		return fmt.Errorf("observability: the %s store can't be read", b.Name)
	}
	traces, err := b.Open(config)
	if err != nil {
		return err
	}
	origins := splitList(config("query.allowed-origins"))
	if err := query.CheckOrigins(origins); err != nil {
		return fmt.Errorf("observability: %s: %w", backends.EnvName("query.allowed-origins"), err)
	}
	var cleaner store.Cleaner
	if b.Cleaner != nil {
		if cleaner, err = b.Cleaner(config); err != nil {
			return err
		}
	}
	session, err := newSession(config, log)
	if err != nil {
		return err
	}
	if config("query.keys-url") == "" {
		return coreAddressNotSet("query.keys-url")
	}
	keysURL, err := urlSetting(config, "query.keys-url")
	if err != nil {
		return err
	}
	users, idp, err := userTokens(config)
	if err != nil {
		return err
	}
	runnerCfg, err := runnerSettings(config)
	if err != nil {
		return err
	}
	var runner *query.RunWorker
	if runnerCfg.URL != "" {
		if runner, err = query.NewRunWorker(session, traces, runnerCfg, log); err != nil {
			return fmt.Errorf("observability: %s: %w", backends.EnvName("query.runner-url"), err)
		}
	}
	if b.SchemaReader != nil {
		if err := checkSchema(ctx, b, config); err != nil {
			return err
		}
	}
	keys, ok := query.StartKeys(ctx, keysURL, cmp.Or(config("query.keys-file"), obsinit.KeysFile), session, log)
	if !ok {
		return nil
	}
	users.Keys = keys
	var idpKeys *query.Keys
	if idp != (identityProvider{}) {
		idpKeys = query.StartUserKeys(ctx, idp.keysURL, idp.issuer, log)
		users.Keys = idpKeys
	}
	srv := &http.Server{
		Addr:              cmp.Or(config("query.listen"), defaultListen),
		Handler:           query.NewServer(traces, users, origins, log).RefuseWhileOff(session).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	ln, err := listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("observability: %w", err)
	}
	// The core shows a session as connected, so it starts once reads get in.
	startWorkers(ctx, session, b.Name, traces, cleaner, keys, idpKeys, runner, log)
	log.Info("observability-query: serving", "addr", ln.Addr().String(), "store", b.Name)
	return listenAndServe(ctx, srv, ln)
}

// startWorkers starts the session and the loops that work through it: the
// reporter, the deleter when there is a cleaner login, and the run worker
// only when there is a runner. idpKeys are the identity provider's keys, nil
// when none is set.
func startWorkers(ctx context.Context, session *query.Session, name string, traces store.TraceStore,
	cleaner store.Cleaner, keys, idpKeys *query.Keys, runner *query.RunWorker, log *slog.Logger,
) {
	go session.Run(ctx)
	go query.NewReporter(session, name, traces, keys, idpKeys, runner, log).Run(ctx)
	if cleaner != nil {
		go query.NewDeleter(session, cleaner, log).Run(ctx)
	} else {
		log.Warn("observability-query: no cleaner login; a deleted agent's spans and scores, and a deleted monitor's scores, stay until they expire")
	}
	if runner != nil {
		go runner.Run(ctx)
	}
}

// runnerSettings are the run worker's settings; a zero URL when no runner is set.
func runnerSettings(config func(string) string) (query.RunnerSettings, error) {
	cfg := query.RunnerSettings{URL: config("query.runner-url")}
	if cfg.URL == "" {
		return cfg, nil
	}
	if err := query.CheckRunnerURL(cfg.URL); err != nil {
		return cfg, fmt.Errorf("observability: %s %w", backends.EnvName("query.runner-url"), err)
	}
	traces, err := intSetting(config, "query.runner-batch-traces", query.DefaultRunnerBatchTraces, 20)
	if err != nil {
		return cfg, err
	}
	mb, err := intSetting(config, "query.runner-batch-mb", query.DefaultRunnerBatchBytes>>20, 64)
	if err != nil {
		return cfg, err
	}
	seconds, err := intSetting(config, "query.runner-timeout-seconds", int(query.DefaultRunnerTimeout/time.Second), 3600)
	if err != nil {
		return cfg, err
	}
	cfg.BatchTraces, cfg.BatchBytes, cfg.Timeout = traces, mb<<20, time.Duration(seconds)*time.Second
	return cfg, nil
}

// intSetting is key as a whole number from 1 to most, or def when unset.
func intSetting(config func(string) string, key string, def, most int) (int, error) {
	v := config(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > most {
		return 0, fmt.Errorf("observability: %s must be a whole number from 1 to %d", backends.EnvName(key), most)
	}
	return n, nil
}

// coreHostDefaults fills the addresses query.core-host stands for where unset.
func coreHostDefaults(config func(string) string) (func(string) string, error) {
	host := config("query.core-host")
	if host == "" {
		return config, nil
	}
	if !bareHost(host) {
		return nil, fmt.Errorf("observability: %s must be a host name alone, with no scheme, port or path", backends.EnvName("query.core-host"))
	}
	derived := map[string]string{
		"query.heartbeat-url":   "https://" + host + ":9243/api/internal/v1/workloads/heartbeat",
		"query.keys-url":        "https://" + host + "/auth/external/jwks.json",
		"query.allowed-origins": "https://" + strings.ToLower(host),
	}
	return func(key string) string { return cmp.Or(config(key), derived[key]) }, nil
}

// bareHost reports whether v is dot-separated labels of letters, digits and hyphens.
func bareHost(v string) bool {
	for label := range strings.SplitSeq(v, ".") {
		if label == "" || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if r > unicode.MaxASCII || (!unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-') {
				return false
			}
		}
	}
	return true
}

// coreAddressNotSet is the error for a core address that no key sets.
func coreAddressNotSet(key string) error {
	return fmt.Errorf("observability: %s is not set: set it, or %s to Agent Manager's host name", backends.EnvName(key), backends.EnvName("query.core-host"))
}

// version is reported in heartbeats; the image sets it at build time.
var version = "dev"

// newSession is observability-query's session with the core, from the
// heartbeat URL, the credential file and whether to check the core's
// certificate.
func newSession(config func(string) string, log *slog.Logger) (*query.Session, error) {
	heartbeat := config("query.heartbeat-url")
	if heartbeat == "" {
		return nil, coreAddressNotSet("query.heartbeat-url")
	}
	skipVerify, err := coreSkipVerify(config)
	if err != nil {
		return nil, err
	}
	client, err := query.CoreClient(heartbeat, skipVerify)
	if err != nil {
		return nil, fmt.Errorf("observability: %s: %w", backends.EnvName("query.heartbeat-url"), err)
	}
	if skipVerify {
		log.Warn("observability-query: not checking amp-api's certificate (" + backends.EnvName("query.core-insecure-skip-verify") + "); give amp-api a real certificate in production")
	}
	credential, err := readCredential(config("query.credential-file"))
	if err != nil {
		return nil, err
	}
	instance, err := os.Hostname()
	if err != nil || instance == "" || strings.ContainsFunc(instance, unicode.IsSpace) {
		instance = "default"
	}
	return query.NewSession(heartbeat, credential, instance, version, client, log), nil
}

// identityProvider is where an identity provider's public keys are: at
// keysURL, or, when it is empty, where issuer's discovery document says. The
// zero value is file login, which has none.
type identityProvider struct {
	keysURL string
	issuer  string
}

// userTokens are the user tokens serve accepts, without their keys: file
// login's, signed with the core's keys, or an identity provider's. An issuer
// that is an http or https URL is an identity provider's, whose keys are at
// query.key-manager-jwks-url when it is set, else where the issuer's
// discovery document says.
func userTokens(config func(string) string) (users query.UserTokens, idp identityProvider, err error) {
	const keysKey, issuerKey, audienceKey = "query.key-manager-jwks-url", "query.key-manager-issuer", "query.key-manager-audience"
	users.Issuers = splitList(cmp.Or(config(issuerKey), fileLoginIssuer))
	users.Audiences = splitList(cmp.Or(config(audienceKey), fileLoginAudience))
	for key, list := range map[string][]string{issuerKey: users.Issuers, audienceKey: users.Audiences} {
		if len(list) == 0 {
			return users, idp, fmt.Errorf("observability: %s names none", backends.EnvName(key))
		}
	}
	if slices.Contains(users.Audiences, "*") {
		return users, idp, fmt.Errorf("observability: %s may not be a bare *", backends.EnvName(audienceKey))
	}
	if config(keysKey) != "" {
		if slices.Contains(users.Issuers, fileLoginIssuer) {
			return users, idp, fmt.Errorf("observability: %s is set, so set %s to the identity provider's issuer too", backends.EnvName(keysKey), backends.EnvName(issuerKey))
		}
		idp.keysURL, err = urlSetting(config, keysKey)
		return users, idp, err
	}
	provider := func(issuer string) bool { return query.CheckKeysURL(issuer) == nil }
	switch {
	case !slices.ContainsFunc(users.Issuers, provider):
		return users, idp, nil
	case len(users.Issuers) == 1:
		idp.issuer = users.Issuers[0]
		return users, idp, nil
	}
	return users, idp, fmt.Errorf("observability: %s names an identity provider and other issuers, so set %s to the keys address they share", backends.EnvName(issuerKey), backends.EnvName(keysKey))
}

// urlSetting is the URL in key, which must be one keys can be downloaded
// from.
func urlSetting(config func(string) string, key string) (string, error) {
	v := config(key)
	if err := query.CheckKeysURL(v); err != nil {
		return "", fmt.Errorf("observability: %s %w", backends.EnvName(key), err)
	}
	return v, nil
}

// coreSkipVerify is query.core-insecure-skip-verify: true or false,
// unset meaning false.
func coreSkipVerify(config func(string) string) (bool, error) {
	switch config("query.core-insecure-skip-verify") {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	}
	return false, fmt.Errorf("observability: %s must be true or false", backends.EnvName("query.core-insecure-skip-verify"))
}

// readCredential reads the workload credential from its file; the error
// never holds it.
func readCredential(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("observability: %s is not set", backends.EnvName("query.credential-file"))
	}
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return "", fmt.Errorf("observability: %s: %w", backends.EnvName("query.credential-file"), err)
	}
	c := strings.TrimSpace(string(b))
	if c == "" {
		return "", fmt.Errorf("observability: the credential file %s is empty", path)
	}
	return c, nil
}

// listenAndServe serves on ln until ctx ends, then shuts down.
func listenAndServe(ctx context.Context, srv *http.Server, ln net.Listener) error {
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// checkSchema refuses a store whose schema is behind this build.
func checkSchema(ctx context.Context, b *backends.Backend, config func(string) string) error {
	s, err := b.SchemaReader(config)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, schemaCheckTimeout)
	defer cancel()
	pending, err := store.Pending(ctx, s)
	if err != nil {
		return fmt.Errorf("observability: %w", err)
	}
	if len(pending) > 0 {
		return fmt.Errorf("observability: the %s schema is behind this build (%s not applied); run amp-observability migrate", b.Name, strings.Join(pending, ", "))
	}
	return nil
}

// splitList is a comma-separated setting's values.
func splitList(v string) []string {
	var out []string
	for p := range strings.SplitSeq(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
