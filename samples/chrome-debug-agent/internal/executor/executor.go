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

// Package executor runs chrome-devtools-mcp as a child process (one per
// session, so one Chrome per session) and calls its tools. It is the only
// code that reaches the browser.
package executor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options configure how chrome-devtools-mcp and Chrome are started.
type Options struct {
	Command        []string // e.g. ["chrome-devtools-mcp"] or ["npx","-y","chrome-devtools-mcp@1.13.0"]
	ChromePath     string   // passed as --executablePath when set
	ProxyServer    string   // egress proxy, passed as --proxyServer when set
	ChromeArgs     []string // extra Chrome flags, e.g. --no-sandbox in containers
	FilesystemRoot string   // the only directory tools may write to (evidence)
	ToolTimeout    time.Duration
}

// Fixed flags. They are not configurable because they are security or
// privacy controls:
//   - --no-usage-statistics / --no-performance-crux: by default the server
//     sends usage data and trace URLs to Google.
//   - --no-javascript-evaluation: removes evaluate_script and set_logpoints at
//     the source, below the harness's own denial.
//   - --no-file-navigations: refuses file: URLs, below the harness's check.
//   - --redactNetworkHeaders: strips sensitive headers from network output.
//   - --isolated: a temporary profile, deleted when the browser closes.
func (o Options) args() []string {
	a := append([]string{}, o.Command[1:]...)
	a = append(a,
		"--headless",
		"--isolated",
		"--no-usage-statistics",
		"--no-performance-crux",
		"--no-javascript-evaluation",
		"--no-file-navigations",
		"--redactNetworkHeaders",
		"--viewport=1280x800",
		"--chromeArg=--disable-quic",
		"--chromeArg=--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
	)
	if o.ChromePath != "" {
		a = append(a, "--executablePath="+o.ChromePath)
	}
	if o.ProxyServer != "" {
		a = append(a, "--proxyServer="+o.ProxyServer)
	}
	if o.FilesystemRoot != "" {
		a = append(a, "--filesystemRoot="+o.FilesystemRoot)
	}
	for _, c := range o.ChromeArgs {
		a = append(a, "--chromeArg="+c)
	}
	return a
}

// Browser is one chrome-devtools-mcp process and its Chrome.
type Browser struct {
	cs      *mcp.ClientSession
	timeout time.Duration
}

// Start launches chrome-devtools-mcp and connects to it over stdio.
func Start(ctx context.Context, o Options) (*Browser, error) {
	if len(o.Command) == 0 {
		return nil, fmt.Errorf("no MCP command configured")
	}
	cmd := exec.Command(o.Command[0], o.args()...)
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "chrome-debug-agent", Version: "0.1.0"}, nil)
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cs, err := client.Connect(cctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: 3 * time.Second}, nil)
	if err != nil {
		return nil, fmt.Errorf("start chrome-devtools-mcp: %w", err)
	}
	t := o.ToolTimeout
	if t <= 0 {
		t = 30 * time.Second
	}
	return &Browser{cs: cs, timeout: t}, nil
}

// Result is the text output of a tool call.
type Result struct {
	Text    string
	IsError bool
}

// Call runs one tool with a timeout.
func (b *Browser) Call(ctx context.Context, tool string, args map[string]any) (Result, error) {
	if args == nil {
		args = map[string]any{}
	}
	cctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	r, err := b.cs.CallTool(cctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", tool, err)
	}
	var sb strings.Builder
	for _, c := range r.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			sb.WriteString(v.Text)
		case *mcp.ImageContent:
			sb.WriteString("[image omitted]")
		default:
			sb.WriteString("[non-text content omitted]")
		}
	}
	return Result{Text: sb.String(), IsError: r.IsError}, nil
}

// Close stops chrome-devtools-mcp, which closes Chrome and deletes its
// temporary profile.
func (b *Browser) Close() error { return b.cs.Close() }
