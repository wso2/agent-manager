// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
)

func monitorRunRecords(rec *captureRecorder, action audit.Action) []audit.Event {
	var out []audit.Event
	for _, e := range rec.events {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

func scheduledMonitor() models.Monitor {
	m := futureMonitor("ou-acme", 10, time.Now())
	m.ProjectName = "support"
	m.AgentName = "triage-agent"
	m.EnvironmentName = "production"
	m.Evaluators = []models.MonitorEvaluator{
		{Identifier: "answer_relevancy", DisplayName: "Relevancy", Config: map[string]any{"judgeApiKey": "sk-judge-secret"}},
		{Identifier: "toxicity", DisplayName: "Toxicity"},
	}
	return m
}

// runningExecutor starts every run as run, and advances the schedule as advanced says.
func runningExecutor(run *ExecuteMonitorRunResult, advanced bool) *fakeMonitorExecutor {
	return &fakeMonitorExecutor{
		ExecuteMonitorRunFunc: func(context.Context, ExecuteMonitorRunParams) (*ExecuteMonitorRunResult, error) {
			return run, nil
		},
		AdvanceNextRunTimeFunc: func(context.Context, uuid.UUID, time.Time, time.Time) (bool, error) { return advanced, nil },
	}
}

func TestTriggerMonitorRecordsTheRunItStarted(t *testing.T) {
	m := scheduledMonitor()
	runID := uuid.New()
	run := &ExecuteMonitorRunResult{Name: "my-monitor-run-x7k2", Run: &models.MonitorRun{ID: runID}}
	s := newScheduler(&clientmocks.OpenChoreoClientMock{}, &fakeProvisioner{IsThunderModeFunc: func() bool { return false }},
		runningExecutor(run, true), &repomocks.MonitorRepositoryMock{})
	rec := newCaptureRecorder()

	require.NoError(t, s.triggerMonitor(audit.WithRecorder(context.Background(), rec), &m))

	records := monitorRunRecords(rec, audit.ActionMonitorRunStart)
	require.Len(t, records, 1)
	e := records[0]
	assert.Equal(t, audit.OutcomeSuccess, e.Outcome)
	assert.Equal(t, audit.SeverityInfo, e.Severity)
	assert.Equal(t, audit.ActorSystem, e.ActorType)
	assert.Equal(t, systemActorMonitorScheduler, e.ActorID)
	assert.Equal(t, audit.SurfaceSystem, e.Surface)
	assert.Equal(t, "ou-acme", e.OUID)
	assert.Equal(t, "monitor", e.ResourceType)
	assert.Equal(t, m.ID.String(), e.ResourceID)
	assert.Equal(t, "my-monitor", e.ResourceName)
	assert.Equal(t, "support", e.ProjectName)
	assert.Equal(t, "production", e.Environment)
	assert.Equal(t, map[string]any{
		"monitorName":     "my-monitor",
		"agentName":       "triage-agent",
		"runId":           runID.String(),
		"workflowRunName": "my-monitor-run-x7k2",
		"evaluators":      []string{"answer_relevancy", "toxicity"},
	}, e.Details, "evaluators are named, never their config")
	assert.Empty(t, monitorRunRecords(rec, audit.ActionMonitorRunFail))
}

// A stop made while the run was being created leaves the schedule alone, but the run exists and is recorded.
func TestTriggerMonitorRecordsARunStartedAsTheMonitorStopped(t *testing.T) {
	m := scheduledMonitor()
	s := newScheduler(&clientmocks.OpenChoreoClientMock{}, &fakeProvisioner{IsThunderModeFunc: func() bool { return false }},
		runningExecutor(&ExecuteMonitorRunResult{Name: "run-1"}, false), &repomocks.MonitorRepositoryMock{})
	rec := newCaptureRecorder()

	require.NoError(t, s.triggerMonitor(audit.WithRecorder(context.Background(), rec), &m))

	records := monitorRunRecords(rec, audit.ActionMonitorRunStart)
	require.Len(t, records, 1)
	assert.Equal(t, "run-1", records[0].Details["workflowRunName"])
	assert.NotContains(t, records[0].Details, "runId", "no run row, no run id")
}

func TestTriggerMonitorRecordsOnlyTheFailureOfARunThatNeverStarted(t *testing.T) {
	m := scheduledMonitor()
	exec := &fakeMonitorExecutor{
		ExecuteMonitorRunFunc: func(context.Context, ExecuteMonitorRunParams) (*ExecuteMonitorRunResult, error) {
			return nil, errors.New("workflow create failed")
		},
		AdvanceNextRunTimeFunc: func(context.Context, uuid.UUID, time.Time, time.Time) (bool, error) { return true, nil },
	}
	s := newScheduler(&clientmocks.OpenChoreoClientMock{}, &fakeProvisioner{IsThunderModeFunc: func() bool { return false }},
		exec, &repomocks.MonitorRepositoryMock{})
	rec := newCaptureRecorder()

	require.Error(t, s.triggerMonitor(audit.WithRecorder(context.Background(), rec), &m))

	assert.Empty(t, monitorRunRecords(rec, audit.ActionMonitorRunStart))
	assert.Len(t, monitorRunRecords(rec, audit.ActionMonitorRunFail), 1)
}
