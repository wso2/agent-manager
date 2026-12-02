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

package cmdutil

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/wso2/agent-manager/cli/pkg/clients/observersvc"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// maxReadTokenResponse caps the read-token response amctl reads.
const maxReadTokenResponse = 64 << 10

// readToken is a read token for one agent's traces and the URL of
// observability-query, which serves them to it.
type readToken struct {
	Token    string `json:"token"`
	QueryURL string `json:"queryUrl"`
}

// traces is a client for observability-query that reads one agent's traces
// with a read token minted for this command and kept in memory only.
func (f *Factory) traces(ctx context.Context, project, agent string) (*observersvc.Client, error) {
	rt, err := f.mintReadToken(ctx, project, agent)
	if err != nil {
		return nil, err
	}
	if !isQueryURL(rt.QueryURL) {
		return nil, clierr.Newf(clierr.ServerInvalid,
			"the server named %q as observability-query's URL; it must be an http(s) URL with no login, query or fragment", rt.QueryURL)
	}
	bearer := "Bearer " + rt.Token
	return observersvc.NewClient(rt.QueryURL,
		observersvc.WithHTTPClient(f.HTTPClient()),
		observersvc.WithAPIPrefix(""),
		observersvc.WithRequestEditor(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", bearer)
			return nil
		}),
	)
}

// isQueryURL reports whether raw is an http(s) URL with a host and no login,
// query or fragment.
func isQueryURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

// mintReadToken asks the observability module for a read token for project's
// agent, signed in to the current instance.
func (f *Factory) mintReadToken(ctx context.Context, project, agent string) (readToken, error) {
	base, edit, err := f.apiBase(ctx, ModuleBase("observability"))
	if err != nil {
		return readToken{}, err
	}
	body, err := json.Marshal(map[string]string{"project": project, "agent": agent})
	if err != nil {
		return readToken{}, clierr.Newf(clierr.Internal, "encode the read-token request: %v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/read-token", bytes.NewReader(body))
	if err != nil {
		return readToken{}, clierr.Newf(clierr.Internal, "build the read-token request: %v", err)
	}
	if err := edit(ctx, req); err != nil {
		return readToken{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.HTTPClient().Do(req)
	if err != nil {
		return readToken{}, clierr.Newf(clierr.Transport, "mint a read token: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReadTokenResponse))
	if err != nil {
		return readToken{}, clierr.Newf(clierr.Transport, "mint a read token: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		return readToken{}, readTokenError(resp.StatusCode, raw)
	}
	var rt readToken
	if err := json.Unmarshal(raw, &rt); err != nil || rt.Token == "" || rt.QueryURL == "" {
		return readToken{}, clierr.New(clierr.ServerInvalid, "the server's read token response holds no token or query URL")
	}
	return rt, nil
}

// readTokenError explains a refused read-token request. A 404 without the
// module's error field is the server's own: the observability module is not
// enabled.
func readTokenError(status int, body []byte) clierr.CLIError {
	var e struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &e)
	if status == http.StatusNotFound && e.Error == "" {
		return clierr.CLIError{
			Status: status, Code: clierr.FeatureUnavailable,
			Message: "the observability module is not enabled on this server", AdditionalData: map[string]any{},
		}
	}
	code := clierr.ServerError
	switch status {
	case http.StatusBadRequest:
		code = clierr.Validation
	case http.StatusUnauthorized:
		code = clierr.Unauthorized
	case http.StatusForbidden:
		code = clierr.Forbidden
	case http.StatusNotFound:
		code = clierr.NotFound
	}
	msg := e.Message
	if msg == "" {
		msg = fmt.Sprintf("the observability module returned %d", status)
	}
	return clierr.CLIError{Status: status, Code: code, Message: msg, AdditionalData: map[string]any{}}
}
