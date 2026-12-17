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

// Package mcpprobev1 is the mcp-probe/v1 capability: the core connects to an MCP server at a URL and reads what it
// offers, with the same address checks and rate limits as the MCP server routes.
package mcpprobev1

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// ID is the capability. The core provides it; a module that fronts a URL looks it up when it reads one.
var ID = modkit.Cap[Prober]("mcp-probe/v1")

// Request is one URL to read.
type Request struct {
	// Caller identifies who asks, for the per-caller limit, such as "<org id>/<subject>".
	Caller string
	URL    string
	// HeaderName and HeaderValue authenticate to the server; both empty for none.
	HeaderName  string
	HeaderValue string
}

// Info is what an MCP server offers. Tools, Prompts and Resources are JSON arrays.
type Info struct {
	SpecVersions []string
	Tools        json.RawMessage
	Prompts      json.RawMessage
	Resources    json.RawMessage
}

// Errors a probe wraps, so a module can answer the caller without knowing the core's own errors.
var (
	// ErrRefused: the URL is not one the core connects to, such as a private address.
	ErrRefused = errors.New("the MCP server URL is not allowed")
	// ErrUnreachable: nothing answered as an MCP server at the URL.
	ErrUnreachable = errors.New("the MCP server URL is unreachable")
	// ErrUnauthorized: the server refused the credential.
	ErrUnauthorized = errors.New("the MCP server refused the credential")
	// ErrBusy: the caller has too many probes in progress.
	ErrBusy = errors.New("too many MCP server probes in progress")
)

// Prober reads MCP servers.
type Prober interface {
	// Probe connects to the URL and lists its tools, prompts and resources. It fails with an error that wraps one
	// of the errors above when it is the caller's, or with any other error when it is the core's.
	Probe(ctx context.Context, req Request) (Info, error)
}
