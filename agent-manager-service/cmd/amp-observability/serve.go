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
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsinit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/planedb"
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
		if config("query.keys-url") == "" {
			return coreAddressNotSet("query.keys-url")
		}
		if keysURL, err = urlSetting(config, "query.keys-url"); err != nil {
			return err
		}
		whose = "amp-api"
	}
	signer, err := query.LoadSigner(cmp.Or(config("query.signing-key-file"), obsinit.SigningKeyFile))
	if err != nil {
		return fmt.Errorf("observability: %s: %w", backends.EnvName("query.signing-key-file"), err)
	}
	signer.RefuseWhileOff(channel)
	sealer, err := query.LoadSealer(cmp.Or(config("query.encryption-key-file"), obsinit.EncryptionKeyFile))
	if err != nil {
		return fmt.Errorf("observability: %s: %w", backends.EnvName("query.encryption-key-file"), err)
	}
	database := planedb.Config{
		URL: config("query.database-url"), User: config("query.database-user"), Password: config("query.database-password"),
		File: cmp.Or(config("query.database-file"), obsinit.DatabaseFile),
	}
	db, err := planedb.Open(ctx, database, log)
	if err != nil {
		return fmt.Errorf("observability: observability-query's own database (%s, %s): %w", backends.EnvName("query.database-url"), backends.EnvName("query.database-file"), err)
	}
	settings := query.NewSettings(db, sealer, channel.Reopen, log)
	// The schedule ends before its database closes.
	var scheduling sync.WaitGroup
	defer func() {
		cancel()
		scheduling.Wait()
		planedb.Close(db)
	}()
	if b.SchemaReader != nil {
		if err := checkSchema(ctx, b, config); err != nil {
			return err
		}
	}
	users.Keys = query.StartKeys(ctx, whose, keysURL, idp.issuer, log)
	names := query.NewNames(channel.SendContext)
	srv := &http.Server{
		Addr: cmp.Or(config("query.listen"), defaultListen),
		Handler: query.NewServer(traces, users, origins, log).RefuseWhileOff(channel).ServeKeys(signer).ServeRuns(db).
			ServeMCP(names, publicURL, authorizationServer).Handler(),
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
	// amp-api shows an open channel as connected, so it opens once reads get in.
	var deleter *query.Deleter
	if cleaner != nil {
		deleter = query.NewDeleter(cleaner, log)
	} else {
		log.Warn("observability-query: no cleaner login; deleted agents' spans stay, and their deletes wait in amp-api until one is set")
	}
	channel.Handle(obsproto.KindAgentDeleted, query.AgentDeletes(settings, deleter))
	channel.Handle(obsproto.KindKeySign, query.NewKeySigner(channel, signer, log).Sign)
	channel.HandleCopy(obsproto.CopySettings, settings)
	channel.Handle(obsproto.KindSettingChanged, settings.Changed)
	runReports := query.NewRunReports(db, channel.SendForConfirm, log)
	channel.Handle(obsproto.KindConfirm, runReports.Confirmed)
	channel.Handle(obsproto.KindRunRerun, query.Reruns(db, log))
	channel.Handle(obsproto.KindNamesFound, names.Found)
	go channel.Run(ctx)
	scheduling.Go(func() { query.NewScheduler(db, channel.Off, log).Run(ctx) })
	scheduling.Go(func() { runReports.Run(ctx) })
	go query.NewReporter(channel, b.Name, traces, users.Keys, log).Run(ctx)
	log.Info("observability-query: serving", "addr", ln.Addr().String(), "store", b.Name)
	return listenAndServe(ctx, srv, ln)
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
		"query.channel-url":     "wss://" + host + ":9243" + obsproto.PathChannel,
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

// version is reported when the channel opens; the image sets it at build time.
var version = "dev"

// newChannel is observability-query's channel to amp-api, built from its settings.
func newChannel(config func(string) string, log *slog.Logger) (*query.Channel, error) {
	target := config("query.channel-url")
	if target == "" {
		return nil, coreAddressNotSet("query.channel-url")
	}
	skipVerify, err := coreSkipVerify(config)
	if err != nil {
		return nil, err
	}
	tlsConfig, err := query.CoreTLS(target, skipVerify)
	if err != nil {
		return nil, fmt.Errorf("observability: %s: %w", backends.EnvName("query.channel-url"), err)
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
	return query.NewChannel(target, credential, instance, version, tlsConfig, log), nil
}

// identityProvider is where an identity provider's public keys are: at
// keysURL, or, when it is empty, where issuer's discovery document says. The
// zero value is file login, whose keys are amp-api's at query.keys-url.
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
