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

// An agent create asks the installed EntitlementChecker before any OpenChoreo

package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// latestCommitStub answers GetLatestCommit and records what it was asked; the
// rest of RepositoryService is not used by a build.
type latestCommitStub struct {
	RepositoryService
	sha   string
	err   error
	calls []latestCommitCall
}

type latestCommitCall struct {
	ouID  string
	query LatestCommitQuery
}

func (s *latestCommitStub) GetLatestCommit(_ context.Context, ouID string, query LatestCommitQuery) (string, error) {
	s.calls = append(s.calls, latestCommitCall{ouID: ouID, query: query})
	return s.sha, s.err
}

type triggeredBuild struct {
	commitID string
	trigger  client.BuildTrigger
}

// buildTriggerFixture is a build-ready service for an agent whose source is
// agents/weather in acme/monorepo, recording each build it starts.
func buildTriggerFixture(commits *latestCommitStub) (*agentManagerService, *[]triggeredBuild) {
	svc, _ := buildFixture(&stubBuildEntitlementChecker{})
	svc.gitRepositoryService = commits
	var builds []triggeredBuild
	oc := svc.ocClient.(*clientmocks.OpenChoreoClientMock)
	getComponent := oc.GetComponentFunc
	oc.GetComponentFunc = func(ctx context.Context, org, project, name string) (*models.AgentResponse, error) {
		agent, err := getComponent(ctx, org, project, name)
		if err != nil {
			return nil, err
		}
		agent.Provisioning.Repository = models.Repository{
			Url: "https://github.com/acme/monorepo", Branch: "main", AppPath: "/agents/weather", SecretRef: "acme-pat",
		}
		return agent, nil
	}
	// Like the real client, the commit is resolved from the component the run is
	// made from when none is given.
	oc.TriggerBuildFunc = func(ctx context.Context, ouID, project, name, commitID string, resolveCommit client.CommitResolver, _ string, trigger client.BuildTrigger, _ []client.EnvVar, _ client.BuildClientSource) (*models.BuildResponse, error) {
		if commitID == "" && resolveCommit != nil {
			agent, err := oc.GetComponentFunc(ctx, ouID, project, name)
			if err != nil {
				return nil, err
			}
			commitID = resolveCommit(ctx, agent.Provisioning.Repository)
		}
		builds = append(builds, triggeredBuild{commitID: commitID, trigger: trigger})
		return &models.BuildResponse{BuildParameters: models.BuildParameters{CommitID: commitID}}, nil
	}
	return svc, &builds
}

func TestBuildAgent_IsAManualBuildOfTheLatestCommitUnderTheAppPath(t *testing.T) {
	commits := &latestCommitStub{sha: "abc123"}
	svc, builds := buildTriggerFixture(commits)

	_, err := svc.BuildAgent(tierGrantedCtx(t), "acme", "proj1", "my-agent", "")

	require.NoError(t, err)
	assert.Equal(t, []latestCommitCall{{ouID: "acme", query: LatestCommitQuery{
		Owner: "acme", Repo: "monorepo", Branch: "main", AppPath: "/agents/weather", SecretRef: "acme-pat",
		ProjectName: "proj1", ComponentName: "my-agent",
	}}}, commits.calls)
	assert.Equal(t, []triggeredBuild{{commitID: "abc123", trigger: client.BuildTriggerManual}}, *builds)
}

func TestBuildAgent_BuildsTheCommitItIsGiven(t *testing.T) {
	commits := &latestCommitStub{sha: "abc123"}
	svc, builds := buildTriggerFixture(commits)

	_, err := svc.BuildAgent(tierGrantedCtx(t), "acme", "proj1", "my-agent", "def456")

	require.NoError(t, err)
	assert.Empty(t, commits.calls, "a given commit is not looked up")
	assert.Equal(t, []triggeredBuild{{commitID: "def456", trigger: client.BuildTriggerManual}}, *builds)
}

// A repository the server cannot read still builds, on the branch tip, as it
// did before the lookup was added.
func TestBuildAgent_BuildsTheBranchTipWhenTheLookupFails(t *testing.T) {
	commits := &latestCommitStub{err: errors.New("not found")}
	svc, builds := buildTriggerFixture(commits)

	_, err := svc.BuildAgent(tierGrantedCtx(t), "acme", "proj1", "my-agent", "")

	require.NoError(t, err)
	assert.Equal(t, []triggeredBuild{{commitID: "", trigger: client.BuildTriggerManual}}, *builds)
}

func TestTriggerInitialBuild_IsAnInitialBuildOfTheLatestCommitUnderTheAppPath(t *testing.T) {
	commits := &latestCommitStub{sha: "abc123"}
	svc, builds := buildTriggerFixture(commits)

	err := svc.triggerInitialBuild(tierGrantedCtx(t), "acme", "proj1", createAgentRequest(utils.InternalAgent), nil)

	require.NoError(t, err)
	assert.Equal(t, []latestCommitCall{{ouID: "acme", query: LatestCommitQuery{
		Owner: "acme", Repo: "monorepo", Branch: "main", AppPath: "/agents/weather", SecretRef: "acme-pat",
		ProjectName: "proj1", ComponentName: "my-agent",
	}}}, commits.calls)
	assert.Equal(t, []triggeredBuild{{commitID: "abc123", trigger: client.BuildTriggerInitial}}, *builds)
}
