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
	"reflect"
	"sort"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/gen"
)

// What a restart-bumping write changed, as recorded in agent:restart's
// "change" detail.
const (
	restartChangeEnvVars           = "env-vars"
	restartChangeWorkloadOverrides = "workload-overrides"
	restartChangeDeploySettings    = "deploy-settings"
	restartChangeRuntimeClass      = "runtime-class"
)

// restartChange names what a write that bumped restartedAt changed. Names
// only: a variable's value can be a credential, so it never reaches here.
type restartChange struct {
	kind         string
	added        []string
	changed      []string
	removed      []string
	changedFiles []string
}

// recordAgentRestart records that a write to rb rolled the agent's pods.
//
// It is recorded here, in the writes themselves, because this is the one
// place that knows a restart happened: each write is a no-op when the agent
// has no binding in the environment, and some skip the update when nothing
// changed. A record at the ~15 call sites would claim restarts that never
// happened.
//
// The cause and, for work no request started, the worker come from the
// context (audit.WithCause, audit.WithWorker). Work a request started keeps
// that request's context values, so its record names the user, the request's
// correlationId, method and route.
//
// Fail-open and ancillary: a restart issues no credential, so it must not wait
// on the audit sink; and inside a request it is a side effect of the request's
// operation, not a description of it, so the route's own record is kept.
func recordAgentRestart(ctx context.Context, ouID string, rb *gen.ReleaseBinding, change restartChange) {
	if rb == nil || rb.Spec == nil {
		return
	}
	agentName := rb.Spec.Owner.ComponentName
	envName := rb.Spec.Environment
	cause, causeName := audit.CauseFrom(ctx)

	opts := []audit.Option{
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceAgent, agentName, agentName),
		audit.Project(rb.Spec.Owner.ProjectName),
		audit.Environment(envName),
		audit.WorkerActor(ctx),
		audit.Detail("agentName", agentName),
		audit.Detail("environment", envName),
		audit.Detail("cause", cause),
		audit.Detail("change", change.kind),
	}
	if causeName != "" {
		opts = append(opts, audit.Detail("causeName", causeName))
	}
	for key, names := range map[string][]string{
		"addedVariables":   change.added,
		"changedVariables": change.changed,
		"removedVariables": change.removed,
		"changedFiles":     change.changedFiles,
	} {
		if len(names) > 0 {
			opts = append(opts, audit.Detail(key, names))
		}
	}
	audit.RecordAncillary(ctx, audit.ActionAgentRestart, opts...)
}

// diffEnvVars names the variables that are new in after, differ between
// before and after, or are gone from after. Values are compared, never kept.
func diffEnvVars(before, after []gen.EnvVar) (added, changed, removed []string) {
	prev := make(map[string]gen.EnvVar, len(before))
	for _, ev := range before {
		prev[ev.Key] = ev
	}
	next := make(map[string]struct{}, len(after))
	for _, ev := range after {
		next[ev.Key] = struct{}{}
		old, ok := prev[ev.Key]
		switch {
		case !ok:
			added = append(added, ev.Key)
		case !reflect.DeepEqual(old, ev):
			changed = append(changed, ev.Key)
		}
	}
	for key := range prev {
		if _, ok := next[key]; !ok {
			removed = append(removed, key)
		}
	}
	sort.Strings(added)
	sort.Strings(changed)
	sort.Strings(removed)
	return added, changed, removed
}

// diffFileVars names the file mounts that were added, changed or removed.
func diffFileVars(before, after []gen.FileVar) []string {
	prev := make(map[string]gen.FileVar, len(before))
	for _, f := range before {
		prev[f.Key] = f
	}
	seen := make(map[string]struct{}, len(after))
	var names []string
	for _, f := range after {
		seen[f.Key] = struct{}{}
		if old, ok := prev[f.Key]; !ok || !reflect.DeepEqual(old, f) {
			names = append(names, f.Key)
		}
	}
	for key := range prev {
		if _, ok := seen[key]; !ok {
			names = append(names, key)
		}
	}
	sort.Strings(names)
	return names
}

// containerEnv returns the binding's container env overrides, or nil.
func containerEnv(rb *gen.ReleaseBinding) []gen.EnvVar {
	if rb == nil || rb.Spec == nil || rb.Spec.WorkloadOverrides == nil ||
		rb.Spec.WorkloadOverrides.Container == nil || rb.Spec.WorkloadOverrides.Container.Env == nil {
		return nil
	}
	return *rb.Spec.WorkloadOverrides.Container.Env
}

// containerFiles returns the binding's container file overrides, or nil.
func containerFiles(rb *gen.ReleaseBinding) []gen.FileVar {
	if rb == nil || rb.Spec == nil || rb.Spec.WorkloadOverrides == nil ||
		rb.Spec.WorkloadOverrides.Container == nil || rb.Spec.WorkloadOverrides.Container.Files == nil {
		return nil
	}
	return *rb.Spec.WorkloadOverrides.Container.Files
}
