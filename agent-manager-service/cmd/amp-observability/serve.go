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
	"sync"
	"time"
	"unicode"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsinit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/planedb"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/backends"
)

// defaultListen is observability-controller's address unless configured.
const defaultListen = ":8080"

// defaultRunnerListen is the runner port's address unless configured.
const defaultRunnerListen = ":8081"

// defaultOrgsFile keeps the organizations the plane serves unless configured, in a folder the image gives its user.
const defaultOrgsFile = "/amp/state/plane-orgs.json"

// fileLoginIssuer and fileLoginAudience are in the tokens amp-api gives users
// who sign in with file login.
const (
	fileLoginIssuer   = "amp-file-auth"
	fileLoginAudience = "urn:wso2:amp"
)

// listen opens observability-controller's listener; tests hand in one already
// open.
var listen = net.Listen

const (
	// schemaCheckTimeout bounds the check that the schema was applied.
	schemaCheckTimeout = 10 * time.Second
	// shutdownTimeout is how long requests in flight get on shutdown.
	shutdownTimeout = 10 * time.Second
	// maxHeaderBytes caps a request's headers; a token is at most 16 KiB.
	maxHeaderBytes = 32 << 10
	// runnerReadTimeout is how long a runner has to send a batch's result.
	runnerReadTimeout = 2 * time.Minute
)

// serve runs observability-controller until ctx ends. It refuses to start while
// the store's schema is behind this build. It makes its signing key on its
// first start and serves its public keys at once, while amp-api is down too;
// reads wait for the keys that check user tokens. While the module is off,
// the keys URL serves no key and reads are refused.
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
		log.Warn("observability-controller: " + w)
	}
	if b.Open == nil {
		return fmt.Errorf("observability: the %s store can't be read", b.Name)
	}
	traces, err := b.Open(config)
	if err != nil {
		return err
	}
	origins := splitList(config("controller.allowed_origins"))
	if err := controller.CheckOrigins(origins); err != nil {
		return fmt.Errorf("observability: %s: %w", backends.EnvName("controller.allowed_origins"), err)
	}
	var cleaner store.Cleaner
	if b.Cleaner != nil {
		if cleaner, err = b.Cleaner(config); err != nil {
			return err
		}
	}
	// Scores are read as the reader login and saved as the scorer login, which may only insert them.
	scores, ok := traces.(store.ScoreStore)
	if !ok || b.Scorer == nil {
		return fmt.Errorf("observability: the %s store keeps no scores", b.Name)
	}
	scorer, err := b.Scorer(config)
	if err != nil {
		return err
	}
	// Runs are kept at least as long as the store keeps traces and their scores.
	var retention time.Duration
	if b.Retention != nil {
		if retention, err = b.Retention(config); err != nil {
			return err
		}
	}
	channel, err := newChannel(config, log)
	if err != nil {
		return err
	}
	users, idp, err := userTokens(config)
	if err != nil {
		return err
	}
	publicURL, authorizationServer, err := mcpSettings(config)
	if err != nil {
		return err
	}
	// Tokens for the MCP server's address are accepted too, as amp-api accepts its own MCP server's.
	if publicURL != "" {
		users.Audiences = append(users.Audiences, publicURL+"/mcp")
	}
	// With file login, user tokens are checked with amp-api's keys.
	whose, keysURL := "the identity provider", idp.keysURL
	if idp == (identityProvider{}) {
		if config("controller.keys_url") == "" {
			return coreAddressNotSet("controller.keys_url")
		}
		if keysURL, err = urlSetting(config, "controller.keys_url"); err != nil {
			return err
		}
		whose = "amp-api"
	}
	sealer, err := controller.LoadSealer(cmp.Or(config("controller.encryption_key_file"), obsinit.EncryptionKeyFile))
	if err != nil {
		return fmt.Errorf("observability: %s: %w", backends.EnvName("controller.encryption_key_file"), err)
	}
	database := planedb.Config{
		URL: config("controller.database_url"), User: config("controller.database_user"), Password: config("controller.database_password"),
		File: cmp.Or(config("controller.database_file"), obsinit.DatabaseFile),
	}
	db, err := planedb.Open(ctx, database, log)
	if err != nil {
		return fmt.Errorf("observability: observability-controller's own database (%s, %s): %w", backends.EnvName("controller.database_url"), backends.EnvName("controller.database_file"), err)
	}
	settings := controller.NewSettings(db, sealer, channel.Reopen, log)
	// The schedule ends before its database closes.
	var scheduling sync.WaitGroup
	defer func() {
		cancel()
		scheduling.Wait()
		planedb.Close(db)
	}()
	signer, err := controller.LoadSigner(cmp.Or(config("controller.signing_key_file"), obsinit.SigningKeyFile), db)
	if err != nil {
		return fmt.Errorf("observability: %s: %w", backends.EnvName("controller.signing_key_file"), err)
	}
	signer.RefuseWhileOff(channel)
	// The organizations the plane serves, kept so a restart knows them before amp-api answers.
	orgs, err := controller.LoadOrgs(cmp.Or(config("controller.orgs_file"), defaultOrgsFile), log)
	if err != nil {
		return fmt.Errorf("observability: %w", err)
	}
	channel.HandleCopy(obsproto.PartOrgs, orgs)
	channel.HandleNow(obsproto.KindPlaneOrgs, orgs.Changed)
	if b.SchemaReader != nil {
		if err := checkSchema(ctx, b, config); err != nil {
			return err
		}
	}
	users.Keys = controller.StartKeys(ctx, whose, keysURL, idp.issuer, log)
	names := controller.NewNames(channel.SendContext)
	srv := &http.Server{
		Addr: cmp.Or(config("controller.listen"), defaultListen),
		Handler: controller.NewServer(traces, users, origins, log).RefuseWhileOff(channel).ServeOnly(orgs).ServeKeys(signer).ServeRuns(db, scores).
			ServeMCP(names, publicURL, authorizationServer).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	runners, err := newRunners(config, log)
	if err != nil {
		return err
	}
	batch, err := workerSettings(config)
	if err != nil {
		return err
	}
	runReports := controller.NewRunReports(db, channel.SendForConfirm, log)
	worker, err := controller.NewRunWorker(db, scorer, b.Name, settings, traces, runners, runReports.Send, channel.Off, batch, log)
	if err != nil {
		return fmt.Errorf("observability: %w", err)
	}
	// The runner port: the runner routes and nothing else, never the user API's port.
	runnerSrv := &http.Server{
		Addr:              cmp.Or(config("controller.runner_listen"), defaultRunnerListen),
		Handler:           runners.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       runnerReadTimeout,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    maxHeaderBytes,
		// A runner's request for work waits up to 50 seconds; it ends when the stop starts.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	if runnerSrv.Addr == srv.Addr {
		return fmt.Errorf("observability: %s and %s must differ: the runner routes have a port of their own", backends.EnvName("controller.runner_listen"), backends.EnvName("controller.listen"))
	}
	ln, err := listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("observability: %w", err)
	}
	runnerLn, err := listen("tcp", runnerSrv.Addr)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("observability: the runner port: %w", err)
	}
	// amp-api shows an open channel as connected, so it opens once reads get in.
	var deleter *controller.Deleter
	if cleaner != nil {
		deleter = controller.NewDeleter(cleaner, log)
	} else {
		log.Warn("observability-controller: no cleaner login; deleted agents' spans and scores stay, and their deletes wait in amp-api until one is set")
	}
	channel.Handle(obsproto.KindAgentDeleted, controller.AgentDeletes(settings, deleter))
	controller.NewKeySigner(channel, signer, log).ServeOnly(orgs).Register()
	channel.HandleCopy(obsproto.CopySettings, settings)
	channel.Handle(obsproto.KindSettingChanged, settings.Changed)
	channel.Handle(obsproto.KindConfirm, runReports.Confirmed)
	channel.Handle(obsproto.KindRunRerun, controller.Reruns(db, log))
	channel.Handle(obsproto.KindNamesFound, names.Found)
	go channel.Run(ctx)
	scheduling.Go(func() { controller.NewScheduler(db, channel.Off, log).ExpireOld(retention).Run(ctx) })
	scheduling.Go(func() { runReports.Run(ctx) })
	scheduling.Go(func() { worker.Run(ctx) })
	go runners.Sweep(ctx)
	go controller.NewReporter(channel, b.Name, traces, users.Keys, log).ReportRuns(runners, db).Run(ctx)
	log.Info("observability-controller: serving", "addr", ln.Addr().String(), "runnerAddr", runnerLn.Addr().String(), "store", b.Name)
	return listenAndServe(ctx, served{srv, ln}, served{runnerSrv, runnerLn})
}

// newRunners serves the evaluation runners that send the runner token in controller.runner_token_file.
func newRunners(config func(string) string, log *slog.Logger) (*controller.Runners, error) {
	path := cmp.Or(config("controller.runner_token_file"), obsinit.RunnerTokenFile)
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return nil, fmt.Errorf("observability: %s: %w; amp-observability init writes it", backends.EnvName("controller.runner_token_file"), err)
	}
	runners, err := controller.NewRunners(strings.TrimSpace(string(b)), log)
	if err != nil {
		return nil, fmt.Errorf("observability: the runner token file %s: %w", path, err)
	}
	return runners, nil
}

// workerSettings are how much one batch for a runner holds (controller.runner_batch_traces, controller.runner_batch_mb) and
// the judge hosts runners may call (controller.judge_hosts).
func workerSettings(config func(string) string) (controller.WorkerSettings, error) {
	cfg := controller.WorkerSettings{BatchTraces: controller.DefaultRunnerBatchTraces, BatchBytes: controller.DefaultRunnerBatchBytes}
	hosts, err := controller.ParseJudgeHosts(splitList(config("controller.judge_hosts")))
	if err != nil {
		return cfg, fmt.Errorf("observability: %s: %w", backends.EnvName("controller.judge_hosts"), err)
	}
	cfg.JudgeHosts = hosts
	for _, f := range []struct {
		key  string
		max  int
		into func(int)
	}{
		{"controller.runner_batch_traces", 1000, func(n int) { cfg.BatchTraces = n }},
		{"controller.runner_batch_mb", 64, func(n int) { cfg.BatchBytes = n << 20 }},
	} {
		v := config(f.key)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > f.max {
			return cfg, fmt.Errorf("observability: %s must be a number from 1 to %d", backends.EnvName(f.key), f.max)
		}
		f.into(n)
	}
	return cfg, nil
}

// coreHostDefaults fills the addresses controller.core_host stands for where unset.
func coreHostDefaults(config func(string) string) (func(string) string, error) {
	host := config("controller.core_host")
	if host == "" {
		return config, nil
	}
	if !bareHost(host) {
		return nil, fmt.Errorf("observability: %s must be a host name alone, with no scheme, port or path", backends.EnvName("controller.core_host"))
	}
	derived := map[string]string{
		"controller.channel_url":     "wss://" + host + ":9243" + obsproto.PathChannel,
		"controller.keys_url":        "https://" + host + "/auth/external/jwks.json",
		"controller.allowed_origins": "https://" + strings.ToLower(host),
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
	return fmt.Errorf("observability: %s is not set: set it, or %s to Agent Manager's host name", backends.EnvName(key), backends.EnvName("controller.core_host"))
}

// version is reported when the channel opens; the image sets it at build time.
var version = "dev"

// newChannel is observability-controller's channel to amp-api, built from its settings.
func newChannel(config func(string) string, log *slog.Logger) (*controller.Channel, error) {
	target := config("controller.channel_url")
	if target == "" {
		return nil, coreAddressNotSet("controller.channel_url")
	}
	skipVerify, err := coreSkipVerify(config)
	if err != nil {
		return nil, err
	}
	tlsConfig, err := controller.CoreTLS(target, skipVerify)
	if err != nil {
		return nil, fmt.Errorf("observability: %s: %w", backends.EnvName("controller.channel_url"), err)
	}
	if skipVerify {
		log.Warn("observability-controller: not checking amp-api's certificate (" + backends.EnvName("controller.core_insecure_skip_verify") + "); give amp-api a real certificate in production")
	}
	credential, err := readCredential(config("controller.credential_file"))
	if err != nil {
		return nil, err
	}
	instance, err := os.Hostname()
	if err != nil || instance == "" || strings.ContainsFunc(instance, unicode.IsSpace) {
		instance = "default"
	}
	return controller.NewChannel(target, credential, instance, version, tlsConfig, log), nil
}

// identityProvider is where an identity provider's public keys are: at
// keysURL, or, when it is empty, where issuer's discovery document says. The
// zero value is file login, whose keys are amp-api's at controller.keys_url.
type identityProvider struct {
	keysURL string
	issuer  string
}

// userTokens are the user tokens serve accepts, without their keys: file
// login's, signed with the core's keys, or an identity provider's. An issuer
// that is an http or https URL is an identity provider's, whose keys are at
// controller.key_manager_jwks_url when it is set, else where the issuer's
// discovery document says.
func userTokens(config func(string) string) (users controller.UserTokens, idp identityProvider, err error) {
	const keysKey, issuerKey, audienceKey = "controller.key_manager_jwks_url", "controller.key_manager_issuer", "controller.key_manager_audience"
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
	provider := func(issuer string) bool { return controller.CheckKeysURL(issuer) == nil }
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
	if err := controller.CheckKeysURL(v); err != nil {
		return "", fmt.Errorf("observability: %s %w", backends.EnvName(key), err)
	}
	return v, nil
}

// coreSkipVerify is controller.core_insecure_skip_verify: true or false,
// unset meaning false.
func coreSkipVerify(config func(string) string) (bool, error) {
	switch config("controller.core_insecure_skip_verify") {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	}
	return false, fmt.Errorf("observability: %s must be true or false", backends.EnvName("controller.core_insecure_skip_verify"))
}

// readCredential reads the workload credential from its file; the error
// never holds it.
func readCredential(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("observability: %s is not set", backends.EnvName("controller.credential_file"))
	}
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return "", fmt.Errorf("observability: %s: %w", backends.EnvName("controller.credential_file"), err)
	}
	c := strings.TrimSpace(string(b))
	if c == "" {
		return "", fmt.Errorf("observability: the credential file %s is empty", path)
	}
	return c, nil
}

// served is a server and the listener it serves on.
type served struct {
	srv *http.Server
	ln  net.Listener
}

// listenAndServe serves each server on its listener until ctx ends or one of them stops, then shuts all down.
func listenAndServe(ctx context.Context, all ...served) error {
	errc := make(chan error, len(all))
	for _, s := range all {
		go func() { errc <- s.srv.Serve(s.ln) }()
	}
	var first error
	stopped := 0
	select {
	case first = <-errc:
		stopped++
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	for _, s := range all {
		if err := s.srv.Shutdown(sctx); err != nil && first == nil {
			first = err
		}
	}
	for ; stopped < len(all); stopped++ {
		if err := <-errc; !errors.Is(err, http.ErrServerClosed) && first == nil {
			first = err
		}
	}
	return first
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
