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
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsinit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/backends"
)

// defaultListen is observability-query's address unless configured.
const defaultListen = ":8080"

// listen opens observability-query's listener; tests hand in one already open.
var listen = net.Listen

const (
	// keysWatchInterval is how often serve looks for a new keys file.
	keysWatchInterval = 10 * time.Second
	// schemaCheckTimeout bounds the check that the schema was applied.
	schemaCheckTimeout = 10 * time.Second
	// shutdownTimeout is how long requests in flight get on shutdown.
	shutdownTimeout = 10 * time.Second
	// maxHeaderBytes caps a request's headers; a token is at most 8 KiB.
	maxHeaderBytes = 16 << 10
)

// serve runs observability-query until ctx ends. It refuses to start while
// the store's schema is behind this build, or without a good keys file.
func serve(ctx context.Context, config func(string) string, log *slog.Logger) error {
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
	keys, err := query.LoadKeys(cmp.Or(config("query.keys-file"), obsinit.KeysFile), log)
	if err != nil {
		return fmt.Errorf("observability: %w", err)
	}
	if b.SchemaReader != nil {
		if err := checkSchema(ctx, b, config); err != nil {
			return err
		}
	}
	srv := &http.Server{
		Addr:              cmp.Or(config("query.listen"), defaultListen),
		Handler:           query.NewServer(traces, keys, origins, log).Handler(),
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
	go keys.Watch(ctx, keysWatchInterval)
	log.Info("observability-query: serving", "addr", ln.Addr().String(), "store", b.Name)
	return listenAndServe(ctx, srv, ln)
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
