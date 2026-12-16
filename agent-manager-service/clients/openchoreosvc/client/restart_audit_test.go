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

package client

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/gen"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
)

// capturingRecorder keeps every event recorded through it.
type capturingRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *capturingRecorder) Record(_ context.Context, e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *capturingRecorder) RecordSync(ctx context.Context, e audit.Event) error {
	r.Record(ctx, e)
	return nil
}

func (r *capturingRecorder) Close(context.Context) error { return nil }

// restarts returns the agent:restart events recorded.
func (r *capturingRecorder) restarts() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []audit.Event
	for _, e := range r.events {
		if e.Action == audit.ActionAgentRestart {
			out = append(out, e)
		}
	}
	return out
}

func recordingContext() (context.Context, *capturingRecorder) {
	rec := &capturingRecorder{}
	return audit.WithRecorder(context.Background(), rec), rec
}

func strPtr(s string) *string { return &s }

// restartBinding is a deployed agent's binding carrying the given env and file overrides.
func restartBinding(env []gen.EnvVar, files []gen.FileVar) gen.ReleaseBinding {
	rb := gen.ReleaseBinding{
		Metadata: gen.ObjectMeta{Name: "myagent-dev"},
		Spec: &gen.ReleaseBindingSpec{
			Environment: "dev",
			WorkloadOverrides: &gen.WorkloadOverrides{Container: &gen.ContainerOverride{
				Env:   &env,
				Files: &files,
			}},
			ComponentTypeEnvironmentConfigs: &map[string]interface{}{"runtimeClassName": "gvisor"},
		},
	}
	rb.Spec.Owner.ComponentName = "myagent"
	rb.Spec.Owner.ProjectName = "proj"
	return rb
}

func existingEnv() []gen.EnvVar {
	return []gen.EnvVar{
		{Key: "KEEP", Value: strPtr("same")},
		{Key: "ROTATED", Value: strPtr("old-secret-value")},
		{Key: "GONE", Value: strPtr("bye")},
	}
}

// assertNoValues fails if any detail of e holds one of the given values.
func assertNoValues(t *testing.T, e audit.Event, values ...string) {
	t.Helper()
	raw, err := json.Marshal(e.Details)
	require.NoError(t, err)
	for _, v := range values {
		assert.NotContains(t, string(raw), v, "a variable value must never reach the record")
	}
}

func TestUpdateReleaseBindingEnvVars_RecordsTheRestart(t *testing.T) {
	c, puts, _ := releaseBindingStub(t, restartBinding(existingEnv(), nil))
	ctx, rec := recordingContext()

	err := c.UpdateReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev", []EnvVar{
		{Key: "KEEP", Value: "same"},
		{Key: "ROTATED", Value: "new-secret-value"},
		{Key: "ADDED", Value: "new-thing"},
	})
	require.NoError(t, err)
	require.Equal(t, 1, *puts)

	restarts := rec.restarts()
	require.Len(t, restarts, 1)
	e := restarts[0]
	assert.Equal(t, "ou-1", e.OUID)
	assert.Equal(t, audit.ResourceAgent, e.ResourceType)
	assert.Equal(t, "myagent", e.ResourceName)
	assert.Equal(t, "proj", e.ProjectName)
	assert.Equal(t, "dev", e.Environment)
	assert.Equal(t, audit.ClassDeployment, e.ActionClass)
	assert.Equal(t, audit.OutcomeSuccess, e.Outcome)
	assert.Equal(t, "env-vars", e.Details["change"])
	assert.Equal(t, []string{"ADDED"}, e.Details["addedVariables"])
	assert.Equal(t, []string{"ROTATED"}, e.Details["changedVariables"])
	assert.NotContains(t, e.Details, "removedVariables", "an update merges, so nothing is removed")
	assert.Equal(t, audit.CauseUnattributed, e.Details["cause"])
	assert.Equal(t, audit.ActorSystem, e.ActorType)
	assert.Equal(t, audit.SystemActorService, e.ActorID)
	assertNoValues(t, e, "old-secret-value", "new-secret-value", "new-thing", "same")
}

func TestUpdateReleaseBindingEnvVars_NamesTheCauseAndActor(t *testing.T) {
	t.Run("background worker acting for a user", func(t *testing.T) {
		c, _, _ := releaseBindingStub(t, restartBinding(existingEnv(), nil))
		ctx, rec := recordingContext()
		ctx = audit.WithCause(ctx, audit.CauseIdentityProvisioned, "")
		ctx = audit.WithWorker(ctx, "system:agent-thunder-reconciler", "user-0")

		require.NoError(t, c.UpdateReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev",
			[]EnvVar{{Key: "AGENT_CLIENT_ID", Value: "x"}}))

		restarts := rec.restarts()
		require.Len(t, restarts, 1)
		e := restarts[0]
		assert.Equal(t, audit.CauseIdentityProvisioned, e.Details["cause"])
		assert.NotContains(t, e.Details, "causeName")
		assert.Equal(t, audit.ActorSystem, e.ActorType)
		assert.Equal(t, "system:agent-thunder-reconciler", e.ActorID)
		assert.Equal(t, "user-0", e.OnBehalfOf)
		assert.Equal(t, audit.SurfaceSystem, e.Surface)
	})

	t.Run("work detached from a user's request", func(t *testing.T) {
		c, _, _ := releaseBindingStub(t, restartBinding(existingEnv(), nil))
		ctx, rec := recordingContext()
		ctx = audit.WithSource(ctx, audit.Source{Surface: audit.SurfaceAPI, Method: "PUT", Pattern: "/orgs/{orgName}/mcp-proxies/{proxyId}"})
		ctx = jwtassertion.ContextWithTokenClaims(ctx, &jwtassertion.TokenClaims{Sub: "user-1"})
		ctx = context.WithoutCancel(ctx)
		ctx = audit.WithCause(ctx, audit.CauseMCPServerUpdated, "weather")

		require.NoError(t, c.UpdateReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev",
			[]EnvVar{{Key: "MCP_WEATHER_URL", Value: "x"}}))

		restarts := rec.restarts()
		require.Len(t, restarts, 1)
		e := restarts[0]
		assert.Equal(t, audit.CauseMCPServerUpdated, e.Details["cause"])
		assert.Equal(t, "weather", e.Details["causeName"])
		assert.Equal(t, audit.ActorUser, e.ActorType)
		assert.Equal(t, "user-1", e.ActorID)
		assert.Equal(t, "/orgs/{orgName}/mcp-proxies/{proxyId}", e.RequestPath, "the record names the request that started the work")
	})
}

// The restart is a side effect of the request's operation, not a description
// of it: recording it must not stand in for the route's own record.
func TestUpdateReleaseBindingEnvVars_KeepsTheRoutesRecord(t *testing.T) {
	c, _, _ := releaseBindingStub(t, restartBinding(existingEnv(), nil))
	ctx, rec := recordingContext()
	ctx = audit.WithSource(ctx, audit.Source{Surface: audit.SurfaceAPI, Method: "PUT", Pattern: "/x"})
	ctx, scope := audit.NewRequestScope(ctx)

	require.NoError(t, c.UpdateReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev",
		[]EnvVar{{Key: "A", Value: "1"}}))

	require.Len(t, rec.restarts(), 1)
	assert.Equal(t, audit.CauseRequest, rec.restarts()[0].Details["cause"])
	assert.False(t, scope.SemanticEmitted(), "the route's envelope record must still be written")
}

func TestUpdateReleaseBindingEnvVars_NoBindingRecordsNothing(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method, "nothing may be written when the agent is not deployed")
		w.WriteHeader(http.StatusOK)
		require.NoError(t, json.NewEncoder(w).Encode(gen.ReleaseBindingList{}))
	}))
	ctx, rec := recordingContext()

	require.NoError(t, c.UpdateReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev",
		[]EnvVar{{Key: "A", Value: "1"}}))
	assert.Empty(t, rec.restarts(), "no binding means no restart")
}

func TestUpdateReleaseBindingEnvVars_FailedWriteRecordsNothing(t *testing.T) {
	existing := restartBinding(existingEnv(), nil)
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/releasebindings"):
			w.WriteHeader(http.StatusOK)
			require.NoError(t, json.NewEncoder(w).Encode(gen.ReleaseBindingList{Items: []gen.ReleaseBinding{existing}}))
		case r.Method == http.MethodGet:
			w.WriteHeader(http.StatusOK)
			require.NoError(t, json.NewEncoder(w).Encode(existing))
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
		}
	}))
	ctx, rec := recordingContext()

	require.Error(t, c.UpdateReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev",
		[]EnvVar{{Key: "A", Value: "1"}}))
	assert.Empty(t, rec.restarts(), "a write that failed rolled no pod")
}

func TestRemoveReleaseBindingEnvVars_RecordsTheRemovedNames(t *testing.T) {
	c, puts, _ := releaseBindingStub(t, restartBinding(existingEnv(), nil))
	ctx, rec := recordingContext()

	require.NoError(t, c.RemoveReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev", []string{"GONE", "NEVER_SET"}))
	require.Equal(t, 1, *puts)

	restarts := rec.restarts()
	require.Len(t, restarts, 1)
	assert.Equal(t, []string{"GONE"}, restarts[0].Details["removedVariables"], "only names that were there were removed")
	assert.NotContains(t, restarts[0].Details, "addedVariables")
	assertNoValues(t, restarts[0], "bye")
}

func TestReplaceReleaseBindingEnvVars_RecordsAddedChangedAndRemoved(t *testing.T) {
	c, _, _ := releaseBindingStub(t, restartBinding(existingEnv(), nil))
	ctx, rec := recordingContext()

	require.NoError(t, c.ReplaceReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev",
		[]string{"GONE"}, []EnvVar{{Key: "ROTATED", Value: "new-secret-value"}, {Key: "FRESH", Value: "v"}}))

	restarts := rec.restarts()
	require.Len(t, restarts, 1)
	e := restarts[0]
	assert.Equal(t, []string{"FRESH"}, e.Details["addedVariables"])
	assert.Equal(t, []string{"ROTATED"}, e.Details["changedVariables"])
	assert.Equal(t, []string{"GONE"}, e.Details["removedVariables"])
	assertNoValues(t, e, "old-secret-value", "new-secret-value")
}

func TestReplaceReleaseBindingWorkloadOverrides_RecordsTheRestart(t *testing.T) {
	files := []gen.FileVar{
		{Key: "config.yaml", MountPath: "/etc/app", Value: strPtr("a: 1")},
		{Key: "old.txt", MountPath: "/etc/app", Value: strPtr("x")},
	}
	c, _, _ := releaseBindingStub(t, restartBinding(existingEnv(), files))
	ctx, rec := recordingContext()

	require.NoError(t, c.ReplaceReleaseBindingWorkloadOverrides(ctx, "ou-1", "myagent", "dev",
		[]EnvVar{{Key: "KEEP", Value: "same"}, {Key: "NEW", Value: "n"}},
		[]FileVar{{Key: "config.yaml", MountPath: "/etc/app", Value: "a: 2"}}))

	restarts := rec.restarts()
	require.Len(t, restarts, 1)
	e := restarts[0]
	assert.Equal(t, "proj", e.ProjectName, "the project comes from the binding's owner")
	assert.Equal(t, "workload-overrides", e.Details["change"])
	assert.Equal(t, []string{"NEW"}, e.Details["addedVariables"])
	assert.Equal(t, []string{"GONE", "ROTATED"}, e.Details["removedVariables"])
	assert.Equal(t, []string{"config.yaml", "old.txt"}, e.Details["changedFiles"])
	assertNoValues(t, e, "a: 2", "a: 1", "old-secret-value")
}

func TestUpdateReleaseBindingTraitConfigs_RecordsOnlyARealChange(t *testing.T) {
	t.Run("unchanged writes nothing and records nothing", func(t *testing.T) {
		c, puts, _ := releaseBindingStub(t, restartBinding(nil, nil))
		ctx, rec := recordingContext()

		require.NoError(t, c.UpdateReleaseBindingTraitConfigs(ctx, "ou-1", "myagent", "dev",
			map[string]interface{}{}, map[string]interface{}{"runtimeClassName": "gvisor"}))
		assert.Equal(t, 0, *puts)
		assert.Empty(t, rec.restarts())
	})

	t.Run("a change is recorded", func(t *testing.T) {
		c, puts, _ := releaseBindingStub(t, restartBinding(nil, nil))
		ctx, rec := recordingContext()

		require.NoError(t, c.UpdateReleaseBindingTraitConfigs(ctx, "ou-1", "myagent", "dev",
			map[string]interface{}{}, map[string]interface{}{"runtimeClassName": "kata"}))
		require.Equal(t, 1, *puts)
		restarts := rec.restarts()
		require.Len(t, restarts, 1)
		assert.Equal(t, "deploy-settings", restarts[0].Details["change"])
	})
}

func TestEnsureReleaseBindingRuntimeClass_RecordsOnlyACorrection(t *testing.T) {
	t.Run("already correct records nothing", func(t *testing.T) {
		c, _, _ := releaseBindingStub(t, restartBinding(nil, nil))
		ctx, rec := recordingContext()

		require.NoError(t, c.EnsureReleaseBindingRuntimeClass(ctx, "ou-1", "myagent", "dev", "gvisor"))
		assert.Empty(t, rec.restarts())
	})

	t.Run("a correction is recorded with its cause", func(t *testing.T) {
		c, puts, _ := releaseBindingStub(t, restartBinding(nil, nil))
		ctx, rec := recordingContext()
		ctx = audit.WithCause(ctx, audit.CauseRuntimeClassReconciled, "")

		require.NoError(t, c.EnsureReleaseBindingRuntimeClass(ctx, "ou-1", "myagent", "dev", "kata"))
		require.Equal(t, 1, *puts)
		restarts := rec.restarts()
		require.Len(t, restarts, 1)
		assert.Equal(t, "runtime-class", restarts[0].Details["change"])
		assert.Equal(t, audit.CauseRuntimeClassReconciled, restarts[0].Details["cause"])
	})
}

// An undeployed agent has no pods, so a write to its binding restarts nothing.
func TestEnvWritesToAnUndeployedAgentRecordNoRestart(t *testing.T) {
	rb := restartBinding(existingEnv(), nil)
	undeploy := gen.ReleaseBindingSpecStateUndeploy
	rb.Spec.State = &undeploy
	c, puts, _ := releaseBindingStub(t, rb)
	ctx, rec := recordingContext()

	require.NoError(t, c.UpdateReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev",
		[]EnvVar{{Key: "ROTATED", Value: "new-secret-value"}}))

	require.Equal(t, 1, *puts, "the write itself still happens")
	assert.Empty(t, rec.restarts())
}

// The env writers stamp restartedAt to the second: a repeat of the same write within that second leaves the binding
// as it was, and rolls nothing.
func TestAnIdenticalEnvWriteInTheSameSecondRecordsNoRestart(t *testing.T) {
	for attempt := 0; attempt < 3; attempt++ {
		stamp := time.Now().Format(time.RFC3339)
		rb := restartBinding(existingEnv(), nil)
		(*rb.Spec.ComponentTypeEnvironmentConfigs)["restartedAt"] = stamp
		c, _, _ := releaseBindingStub(t, rb)
		ctx, rec := recordingContext()

		require.NoError(t, c.UpdateReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev",
			[]EnvVar{{Key: "KEEP", Value: "same"}}))
		if time.Now().Format(time.RFC3339) != stamp {
			continue // the write crossed a second boundary, so it did move restartedAt
		}
		assert.Empty(t, rec.restarts())
		return
	}
	t.Skip("every attempt crossed a second boundary")
}

func TestAnEnvWriteInTheSameSecondThatChangesAVariableIsRecorded(t *testing.T) {
	rb := restartBinding(existingEnv(), nil)
	(*rb.Spec.ComponentTypeEnvironmentConfigs)["restartedAt"] = time.Now().Format(time.RFC3339)
	c, _, _ := releaseBindingStub(t, rb)
	ctx, rec := recordingContext()

	require.NoError(t, c.UpdateReleaseBindingEnvVars(ctx, "ou-1", "proj", "myagent", "dev",
		[]EnvVar{{Key: "ROTATED", Value: "new-secret-value"}}))

	restarts := rec.restarts()
	require.Len(t, restarts, 1)
	assert.Equal(t, []string{"ROTATED"}, restarts[0].Details["changedVariables"])
}

// A key listed twice resolves to its last entry, as in the rendered workload, and is named once.
func TestDiffEnvVarsComparesTheEffectiveValueOfADuplicateKey(t *testing.T) {
	dup := []gen.EnvVar{{Key: "A", Value: strPtr("1")}, {Key: "A", Value: strPtr("2")}}

	added, changed, removed := diffEnvVars(dup, dup)
	assert.Empty(t, added)
	assert.Empty(t, changed, "an unchanged save of a duplicate key changes nothing")
	assert.Empty(t, removed)

	added, changed, _ = diffEnvVars(nil, dup)
	assert.Equal(t, []string{"A"}, added)
	assert.Empty(t, changed)

	_, changed, _ = diffEnvVars([]gen.EnvVar{{Key: "A", Value: strPtr("1")}}, dup)
	assert.Equal(t, []string{"A"}, changed)
}

func TestDiffEnvVars(t *testing.T) {
	before := []gen.EnvVar{{Key: "A", Value: strPtr("1")}, {Key: "B", Value: strPtr("2")}, {Key: "C", Value: strPtr("3")}}
	after := []gen.EnvVar{{Key: "B", Value: strPtr("2")}, {Key: "C", Value: strPtr("30")}, {Key: "D", Value: strPtr("4")}}

	added, changed, removed := diffEnvVars(before, after)
	assert.Equal(t, []string{"D"}, added)
	assert.Equal(t, []string{"C"}, changed)
	assert.Equal(t, []string{"A"}, removed)
}
