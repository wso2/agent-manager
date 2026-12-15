// Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/app"
	"github.com/wso2/agent-manager/agent-manager-service/audit"
	ocauth "github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/auth"
	"github.com/wso2/agent-manager/agent-manager-service/clients/secretmanagersvc/providers/openchoreo"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

func main() {
	// Parse command-line flags
	serverFlag := flag.Bool("server", true, "start the http Server")
	migrateFlag := flag.Bool("migrate", false, "migrate the database")
	waitForMigrationsFlag := flag.Bool("wait-for-migrations", false, "wait until the database migrations are applied")
	healthcheckFlag := flag.Bool("healthcheck", false, "check the configured HTTP health endpoint and exit")
	thunderSyncFlag := flag.Bool("thunder-sync", false, "add what this release needs to the platform Thunder and exit")
	flag.Parse()

	cfg := config.GetConfig()
	if *healthcheckFlag {
		if err := checkHealth(context.Background(), cfg.ServerHost, cfg.ServerPort); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *thunderSyncFlag {
		if err := runThunderSync(cfg); err != nil {
			if errors.Is(err, thundersvc.ErrThunderSyncNotRetryable) {
				// The Job's pod failure policy fails the Job on this code
				// instead of retrying.
				slog.Error(err.Error())
				os.Exit(thunderSyncExitNotRetryable)
			}
			log.Fatal(err)
		}
		return
	}

	// Open-source: OAuth2 client credentials auth
	authProvider := ocauth.NewAuthProvider(ocauth.Config{
		TokenURL:     cfg.IDP.TokenURL,
		ClientID:     cfg.IDP.ClientID,
		ClientSecret: cfg.IDP.ClientSecret,
		Scope:        strings.Join(cfg.OAuthScopesSupported, " "),
	})

	// Secret management via the OpenChoreo secret management API
	secretProvider := openchoreo.NewProvider()

	// Open-source: DB-backed AgentID provisioning (env-Thunder credential read
	// from Postgres, not a key vault — see DBBackedAgentThunderProvisioning)
	agentThunderProvisioning := services.DBBackedAgentThunderProvisioning()

	app.Run(authProvider, secretProvider, app.Options{
		Server:                   *serverFlag,
		Migrate:                  *migrateFlag,
		WaitForMigrations:        *waitForMigrationsFlag,
		AgentThunderProvisioning: agentThunderProvisioning,
	})
}

// runThunderSync adds to the platform Thunder the scopes, role permissions,
// application scopes and scan client that a fresh install's bootstrap sets up
// and an upgraded install lacks. The chart runs it as a post-install and
// post-upgrade hook Job.
// thunderSyncExitNotRetryable is the exit code of a Thunder sync that a retry
// cannot fix. The Job template's podFailurePolicy matches it.
const thunderSyncExitNotRetryable = 3

// thunderSyncAttempt returns the time one run of the Thunder sync may take,
// from THUNDER_SYNC_ATTEMPT_SECONDS (default 50). The Job's deadline is sized
// from the same value, so every retry fits in it.
func thunderSyncAttempt() (time.Duration, error) {
	v := os.Getenv("THUNDER_SYNC_ATTEMPT_SECONDS")
	if v == "" {
		return 50 * time.Second, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 25 {
		return 0, fmt.Errorf("thunder sync: THUNDER_SYNC_ATTEMPT_SECONDS must be a whole number of at least 25, got %q", v)
	}
	return time.Duration(n) * time.Second, nil
}

func runThunderSync(cfg *config.Config) error {
	t := cfg.Thunder
	if t.BaseURL == "" {
		return fmt.Errorf("thunder sync: THUNDER_BASE_URL is not set")
	}
	attempt, err := thunderSyncAttempt()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), attempt)
	defer cancel()
	syncer := thundersvc.NewPlatformSyncer(t.BaseURL, t.ClientID, t.ClientSecret, t.ResolveToHost, t.ResolvedSystemResourceIdentifier())
	added, err := syncer.Sync(ctx, thundersvc.PlatformSyncOptions{
		// Off, the sync adds nothing of Shadow Agent Discovery or the Agent
		// Registry, and everything else as before.
		ShadowAgentsEnabled: cfg.ShadowAgentsEnabled,
		ScanClientID:        cfg.ShadowRunner.ClientID,
		ScanClientSecret:    cfg.ShadowRunner.ClientSecret,
		// The rest of the attempt is left for the admin API calls.
		TokenWait: attempt - 20*time.Second,
	})
	for _, a := range added {
		slog.Info("Thunder sync: added " + a)
	}
	recordThunderSync(wiring.ProvideAuditRecorder(*cfg, slog.Default()), added, err)
	if err != nil {
		return fmt.Errorf("thunder sync failed: %w", err)
	}
	if len(added) == 0 {
		slog.Info("Thunder sync: nothing to change")
	}
	return nil
}

// recordThunderSync writes the sync's audit record and flushes it before the
// Job exits: what it added to the platform's ThunderID (names only, as the
// sync reports them; never a secret), or that it failed. The changes are
// made in the organization unit the Agent Manager bootstrap set up, so the
// record belongs to that organization.
func recordThunderSync(recorder audit.Recorder, added []string, syncErr error) {
	ctx := audit.WithRecorder(context.Background(), recorder)
	opts := []audit.Option{
		audit.Org(thundersvc.PlatformSyncOUID),
		audit.Actor(audit.ActorSystem, "system:thunder-sync", ""),
		audit.SurfaceOpt(audit.SurfaceSystem),
		audit.Detail("changes", append([]string{}, added...)),
		audit.Detail("changed", len(added)),
	}
	if syncErr != nil {
		opts = append(opts, audit.OutcomeOpt(audit.OutcomeFailure))
	}
	if err := audit.RecordSync(ctx, audit.ActionSystemThunderSync, opts...); err != nil {
		slog.Error("Thunder sync: could not write the audit record", "error", err)
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := recorder.Close(closeCtx); err != nil {
		slog.Error("Thunder sync: could not flush the audit trail", "error", err)
	}
}

// healthProbeIPs returns loopback literals for the configured listener. A
// family-agnostic wildcard bind can accept connections on either family.
func healthProbeIPs(ctx context.Context, host string, lookupIP func(context.Context, string, string) ([]net.IP, error)) ([]net.IP, error) {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") && strings.Contains(host, ":") {
		host = host[1 : len(host)-1]
	}
	ipv4Loopback, ipv6Loopback := net.IPv4(127, 0, 0, 1), net.IPv6loopback
	ip := net.ParseIP(host)
	if host == "" || ip.IsUnspecified() {
		if host == "" || ip.To4() != nil {
			return []net.IP{ipv4Loopback, ipv6Loopback}, nil
		}
		return []net.IP{ipv6Loopback, ipv4Loopback}, nil
	}

	if host == "localhost" {
		addrs, err := lookupIP(ctx, "ip", host)
		if err != nil {
			return nil, fmt.Errorf("resolve health check host: %w", err)
		}
		if len(addrs) > 0 {
			// Match the TCP listener's IPv4 preference for hostnames.
			ip = addrs[0]
			for _, addr := range addrs {
				if addr.To4() != nil {
					ip = addr
					break
				}
			}
		}
	}
	if !ip.IsLoopback() {
		return nil, fmt.Errorf("health check requires a loopback or wildcard server host")
	}
	return []net.IP{ip}, nil
}

// checkHealth probes only the local service. Plain HTTP is intentional: the
// process serves HTTP behind the ingress, and this request never leaves loopback.
func checkHealth(ctx context.Context, host string, port int) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, err := healthProbeIPs(ctx, host, net.DefaultResolver.LookupIP)
	if err != nil {
		return err
	}
	portText := strconv.Itoa(port)
	deadline, _ := ctx.Deadline()
	dialer := &net.Dialer{Deadline: deadline}
	client := &http.Client{
		Transport: &http.Transport{
			// Try the alternate family only when TCP cannot connect. HTTP
			// responses and redirects never trigger a second probe.
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				firstAddr := net.JoinHostPort(ips[0].String(), portText)
				if len(ips) == 1 {
					return dialer.DialContext(ctx, network, firstAddr)
				}
				// Reserve time for the other family if the first dial stalls.
				firstCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
				conn, err := dialer.DialContext(firstCtx, network, firstAddr)
				cancel()
				if err == nil {
					return conn, nil
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ips[1].String(), portText))
			},
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return fmt.Errorf("health check redirects are disabled")
		},
	}
	defer client.CloseIdleConnections()
	healthURL := url.URL{Scheme: "http", Host: net.JoinHostPort(ips[0].String(), portText), Path: "/healthz"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL.String(), nil)
	if err != nil {
		return fmt.Errorf("build health check: %w", err)
	}
	response, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("health check: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("health check returned status %d", response.StatusCode)
	}
	return nil
}
