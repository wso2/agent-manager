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
	"context"
	"net/http"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clients/observersvc"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// traces is a client for observability-controller that reads one agent's traces
// with the signed-in user's token.
func (f *Factory) traces(ctx context.Context, project, agent string) (*observersvc.Client, error) {
	token, err := f.Token(ctx)
	if err != nil {
		return nil, err
	}
	if err := ValidatePathParam("project", project); err != nil {
		return nil, err
	}
	if err := ValidatePathParam("agent name", agent); err != nil {
		return nil, err
	}
	client, err := f.AgentManager(ctx)
	if err != nil {
		return nil, err
	}
	controllerURL, err := traceControllerURL(ctx, client)
	if err != nil {
		return nil, err
	}
	projectID, agentID, err := traceIDs(ctx, client, project, agent)
	if err != nil {
		return nil, err
	}
	// It follows no redirect, so the token goes only to
	// observability-controller's URL.
	hc := *f.HTTPClient()
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return observersvc.NewClient(controllerURL,
		observersvc.WithHTTPClient(&hc),
		observersvc.WithAgent(projectID, agentID),
		observersvc.WithRequestEditor(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+token)
			return nil
		}),
	)
}

// traceControllerURL asks the observability module for the URL of the plane serving the organization; a 501 says the module is off.
func traceControllerURL(ctx context.Context, client *amsvc.ClientWithResponses) (string, error) {
	resp, err := client.GetAgentSetupWithResponse(ctx)
	if err != nil {
		return "", clierr.Newf(clierr.Transport, "%v", err)
	}
	if resp.JSON200 == nil {
		return "", ErrorFromServer[amsvc.ErrorResponse](resp.HTTPResponse, nil)
	}
	if resp.JSON200.ControllerUrl == nil || *resp.JSON200.ControllerUrl == "" {
		return "", clierr.New(clierr.FeatureUnavailable,
			"no observability plane serves this organization: connect one on the Observability plane page in the console")
	}
	return *resp.JSON200.ControllerUrl, nil
}

// traceIDs looks up the IDs of the project and the agent, which observability-controller takes.
func traceIDs(ctx context.Context, client *amsvc.ClientWithResponses, project, agent string) (string, string, error) {
	projResp, err := client.GetProjectWithResponse(ctx, project)
	if err != nil {
		return "", "", clierr.Newf(clierr.Transport, "%v", err)
	}
	if projResp.JSON200 == nil {
		return "", "", ErrorFromServer(projResp.HTTPResponse, FirstNonNil(projResp.JSON404, projResp.JSON500))
	}
	agentResp, err := client.GetAgentWithResponse(ctx, agent, &amsvc.GetAgentParams{Project: project})
	if err != nil {
		return "", "", clierr.Newf(clierr.Transport, "%v", err)
	}
	if agentResp.JSON200 == nil {
		return "", "", ErrorFromServer(agentResp.HTTPResponse, FirstNonNil(agentResp.JSON404, agentResp.JSON500))
	}
	projectID, agentID := projResp.JSON200.Metadata.Uid, agentResp.JSON200.Metadata.Uid
	if projectID == nil || agentID == nil {
		return "", "", clierr.New(clierr.ServerInvalid, "the server gave no project or agent ID")
	}
	return projectID.String(), agentID.String(), nil
}
