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

package create

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmd/agent/a2acard"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// 1 year — matches the MCP create_agent flow.
const externalTokenExpiresIn = "8760h"

// spanKeyWait caps the wait for the agent's span key, as the MCP tool's: the
// agent exists by then, and a key can be got later.
const spanKeyWait = 5 * time.Second

// cardOutcome is the "card" field of create's JSON output, present whenever --card-url was given.
type cardOutcome struct {
	a2acard.SourceResult
	Error string `json:"error,omitempty"`
}

func runExternalPostCreate(ctx context.Context, opts *CreateOptions, agent *amsvc.AgentDocument, client *amsvc.ClientWithResponses, card *cardOutcome) error {
	expires := externalTokenExpiresIn
	body := amsvc.TokenRequest{ExpiresIn: &expires}
	params := &amsvc.CreateSpanKeyParams{Project: opts.Proj}

	keyCtx, cancel := context.WithTimeout(ctx, spanKeyWait)
	defer cancel()
	tokenResp, err := client.CreateSpanKeyWithResponse(keyCtx, agent.Metadata.Name, params, body)
	if err != nil {
		if errors.Is(keyCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return clierr.Newf(clierr.Transport, "the observability data plane didn't answer within %d seconds", int(spanKeyWait/time.Second))
		}
		return clierr.Newf(clierr.Transport, "get the agent's span key: %v", err)
	}
	if tokenResp.JSON200 == nil {
		return spanKeyError(tokenResp)
	}

	if opts.IO.JSON {
		data := map[string]any{
			"agent":          agent,
			"token":          tokenResp.JSON200.Token,
			"tokenExpiresAt": tokenResp.JSON200.ExpiresAt,
		}
		if card != nil {
			data["card"] = card
		}
		return render.JSONSuccess(opts.IO, opts.Scope, data)
	}

	fmt.Fprintln(opts.IO.ErrOut)
	fmt.Fprintf(opts.IO.ErrOut, "Agent API key (shown once):\n  %s\n", tokenResp.JSON200.Token)
	return nil
}

// spanKeyError says why the observability module gave no span key; a 501 says the module is off.
func spanKeyError(resp *amsvc.CreateSpanKeyResp) error {
	status := 0
	if resp.HTTPResponse != nil {
		status = resp.HTTPResponse.StatusCode
	}
	for _, body := range []*amsvc.ObservabilityErrorResponse{resp.JSON400, resp.JSON404, resp.JSON429, resp.JSON503} {
		if body == nil {
			continue
		}
		code := clierr.ServerError
		switch status {
		case http.StatusBadRequest:
			code = clierr.Validation
		case http.StatusNotFound:
			code = clierr.NotFound
		}
		return clierr.CLIError{Status: status, Code: code, Message: body.Message, AdditionalData: map[string]any{}}
	}
	return cmdutil.ErrorFromServer[amsvc.ErrorResponse](resp.HTTPResponse, nil)
}

// spanKeyLater says how to get the agent's span key after create gave none.
func spanKeyLater(opts *CreateOptions, agent string) string {
	return fmt.Sprintf("get one later with Configure instrumentation on the agent's page in the console, or POST /api/v1/observability/agents/%s/span-key?project=%s",
		agent, url.QueryEscape(opts.Proj))
}
