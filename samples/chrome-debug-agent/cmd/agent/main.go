// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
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

// Command agent runs the governed Chrome debug agent.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/config"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/executor"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/harness"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/httpapi"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/ledger"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/llm"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/policy"
	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/session"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("agent stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	evidenceDir, err := filepath.Abs(cfg.EvidenceDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(evidenceDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.LedgerPath), 0o700); err != nil {
		return err
	}
	led, err := ledger.Open(cfg.LedgerPath)
	if err != nil {
		return err
	}
	defer led.Close()

	engine := &policy.Engine{Allowed: cfg.AllowedDomains, Resolver: policy.DefaultResolver}
	model := &llm.Client{BaseURL: cfg.LLMBaseURL, Model: cfg.LLMModel,
		ProviderKey: cfg.LLMProviderKey, BearerKey: cfg.LLMBearerKey}

	h := harness.New(harness.Config{
		MaxSteps:           cfg.MaxSteps,
		MaxClicks:          cfg.MaxClicks,
		MaxHighRisk:        cfg.MaxHighRisk,
		MaxToolOutputChars: cfg.MaxToolOutputChars,
		MaxWallTime:        cfg.MaxWallTime,
		MaxHistory:         cfg.MaxHistory,
		EvidenceDir:        evidenceDir,
		KillSwitchFile:     cfg.KillSwitchFile,
		Env:                cfg.Env,
		AgentID:            cfg.AgentID,
		Browser: executor.Options{
			Command:        cfg.MCPCommand,
			ChromePath:     cfg.ChromePath,
			ProxyServer:    cfg.ProxyServer,
			ChromeArgs:     cfg.ChromeArgs,
			FilesystemRoot: evidenceDir,
			ToolTimeout:    cfg.ToolTimeout,
		},
	}, model, engine, led, log)

	sessions := session.NewManager(cfg.MaxSessions, cfg.SessionIdleTimeout, func(s *session.Session, reason string) {
		_, _ = led.Append(ledger.Record{SessionID: s.ID, Phase: ledger.SessionEvent, User: s.User, Result: "CLOSED_" + reason})
		log.Info("session closed", "session", s.ID, "reason", reason)
	})
	defer sessions.CloseAll()

	srv := &http.Server{
		Addr: ":" + cfg.Port,
		Handler: (&httpapi.Server{
			Harness: h, Sessions: sessions, Ledger: led, Mode: cfg.Mode, Version: cfg.AgentVersion,
			RequireUser: cfg.RequireUser, IdentityHeader: cfg.IdentityHeader, Log: log,
		}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      cfg.MaxWallTime + 30*time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("agent listening", "port", cfg.Port, "mode", cfg.Mode, "tier", cfg.Tier,
		"allowed_domains", cfg.AllowedDomains, "model", cfg.LLMModel, "llm_via_provider", cfg.LLMProviderKey != "")

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}
