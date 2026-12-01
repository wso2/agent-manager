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

// Package config reads the agent's configuration from environment variables
// and refuses unsafe combinations at startup.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/policy"
)

// Config is the full agent configuration.
type Config struct {
	Port         string
	AgentVersion string
	Tier         string // "dev" or "production"
	Env          string // environment label recorded in the ledger
	AgentID      string

	Mode           policy.Mode
	AllowedDomains []string
	RequireUser    bool
	IdentityHeader string

	LLMBaseURL     string
	LLMProviderKey string
	LLMBearerKey   string
	LLMModel       string

	MaxSteps, MaxClicks, MaxHighRisk, MaxSessions, MaxToolOutputChars, MaxHistory int
	MaxWallTime, SessionIdleTimeout, ToolTimeout                                  time.Duration

	MCPCommand     []string
	ChromePath     string
	ChromeArgs     []string
	ProxyServer    string
	LedgerPath     string
	EvidenceDir    string
	KillSwitchFile string
}

// Load reads the configuration.
func Load() (Config, error) {
	var errs []error
	c := Config{
		Port:           env("PORT", "8000"),
		AgentVersion:   env("AGENT_VERSION", "dev"),
		Tier:           strings.ToLower(env("ENVIRONMENT_TIER", "dev")),
		Env:            env("ENVIRONMENT_NAME", "default"),
		AgentID:        env("AMP_AGENT_ID", ""),
		IdentityHeader: env("IDENTITY_HEADER", "Authorization"),
		LLMModel:       env("LLM_MODEL", "gpt-4o-mini"),
		MCPCommand:     strings.Fields(env("MCP_COMMAND", "chrome-devtools-mcp")),
		ChromePath:     env("CHROME_PATH", ""),
		ChromeArgs:     strings.Fields(env("CHROME_EXTRA_ARGS", "")),
		ProxyServer:    env("EGRESS_PROXY_URL", ""),
		LedgerPath:     env("LEDGER_PATH", "./data/ledger.jsonl"),
		EvidenceDir:    env("EVIDENCE_DIR", "./data/evidence"),
		KillSwitchFile: env("KILL_SWITCH_FILE", ""),
	}

	mode, err := policy.ParseMode(env("PERMISSION_MODE", "guarded"))
	errs = append(errs, err)
	c.Mode = mode

	for _, d := range strings.Split(env("ALLOWED_DOMAINS", "*"), ",") {
		if d = strings.TrimSpace(d); d != "" {
			c.AllowedDomains = append(c.AllowedDomains, d)
		}
	}

	c.RequireUser = boolEnv("REQUIRE_USER", c.Tier == "production", &errs)
	c.MaxSteps = intEnv("MAX_STEPS", 15, &errs)
	c.MaxClicks = intEnv("MAX_CLICKS", 10, &errs)
	c.MaxHighRisk = intEnv("MAX_HIGH_RISK_ACTIONS", 3, &errs)
	c.MaxSessions = intEnv("MAX_SESSIONS", 3, &errs)
	c.MaxToolOutputChars = intEnv("MAX_TOOL_OUTPUT_CHARS", 8000, &errs)
	c.MaxHistory = intEnv("MAX_HISTORY_MESSAGES", 60, &errs)
	c.MaxWallTime = durEnv("MAX_WALL_TIME", 120*time.Second, &errs)
	c.SessionIdleTimeout = durEnv("SESSION_IDLE_TIMEOUT", 10*time.Minute, &errs)
	c.ToolTimeout = durEnv("TOOL_TIMEOUT", 30*time.Second, &errs)

	// LLM: an Agent Manager LLM Service Provider when attached, otherwise a
	// direct OpenAI-compatible endpoint for local development.
	if u := os.Getenv("LLM_PROVIDER_URL"); u != "" {
		c.LLMBaseURL = u
		c.LLMProviderKey = os.Getenv("LLM_PROVIDER_KEY")
		if c.LLMProviderKey == "" {
			errs = append(errs, errors.New("LLM_PROVIDER_URL is set but LLM_PROVIDER_KEY is not"))
		}
	} else {
		c.LLMBaseURL = env("OPENAI_BASE_URL", "https://api.openai.com/v1")
		c.LLMBearerKey = os.Getenv("OPENAI_API_KEY")
		if c.LLMBearerKey == "" {
			errs = append(errs, errors.New("set LLM_PROVIDER_URL/LLM_PROVIDER_KEY (Agent Manager) or OPENAI_API_KEY (local)"))
		}
	}

	errs = append(errs, c.validate())
	return c, errors.Join(errs...)
}

// validate refuses combinations the design forbids.
func (c Config) validate() error {
	var errs []error
	if c.Tier != "dev" && c.Tier != "production" {
		errs = append(errs, fmt.Errorf("ENVIRONMENT_TIER must be dev or production, got %q", c.Tier))
	}
	if len(c.AllowedDomains) == 0 {
		errs = append(errs, errors.New("ALLOWED_DOMAINS is empty"))
	}
	wildcard := false
	for _, d := range c.AllowedDomains {
		if d == "*" {
			wildcard = true
		}
	}
	if c.Tier == "production" && wildcard {
		errs = append(errs, errors.New("ALLOWED_DOMAINS=* is not allowed in production; list the domains"))
	}
	if c.Mode == policy.ModeAuto && wildcard {
		errs = append(errs, errors.New("PERMISSION_MODE=auto needs an explicit ALLOWED_DOMAINS list of test sites"))
	}
	if c.Tier == "production" && c.Mode == policy.ModeAuto {
		errs = append(errs, errors.New("PERMISSION_MODE=auto is not allowed in production"))
	}
	if c.Tier == "production" && !c.RequireUser {
		errs = append(errs, errors.New("REQUIRE_USER cannot be false in production"))
	}
	if len(c.MCPCommand) == 0 {
		errs = append(errs, errors.New("MCP_COMMAND is empty"))
	}
	return errors.Join(errs...)
}

func env(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func intEnv(k string, def int, errs *[]error) int {
	v := env(k, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		*errs = append(*errs, fmt.Errorf("%s must be a positive integer, got %q", k, v))
		return def
	}
	return n
}

func durEnv(k string, def time.Duration, errs *[]error) time.Duration {
	v := env(k, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		*errs = append(*errs, fmt.Errorf("%s must be a duration like 30s or 10m, got %q", k, v))
		return def
	}
	return d
}

func boolEnv(k string, def bool, errs *[]error) bool {
	v := env(k, "")
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s must be true or false, got %q", k, v))
		return def
	}
	return b
}
