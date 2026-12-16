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

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/workloadpolicy"

	"golang.org/x/sync/errgroup"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/gen"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// InternalAgentFromKindWorkloadRequest holds the parameters needed to create a Workload CR for a kind-sourced agent.
type InternalAgentFromKindWorkloadRequest struct {
	ImageID   string
	Endpoints []InputInterfaceEndpoint
	Env       []EnvVar
	Files     []FileVar
}

// InputInterfaceEndpoint describes a single exposed endpoint on a kind-sourced agent workload.
type InputInterfaceEndpoint struct {
	Name       string
	Port       int
	Type       string // e.g. "HTTP"
	BasePath   string
	Visibility []string // e.g. ["external"]
	Schema     *EndpointSchema
}

// EndpointSchema holds OpenAPI spec content for an endpoint.
type EndpointSchema struct {
	Content string
	Type    string // e.g. "OPENAPI"
}

// CreateInternalAgentFromKindWorkload creates a Workload CR directly for a kind-sourced agent,
// bypassing the workflow/build system entirely.
func (c *openChoreoClient) CreateInternalAgentFromKindWorkload(ctx context.Context, ouID, projectName, componentName string, req InternalAgentFromKindWorkloadRequest) error {
	namespaceName := c.NamespaceFor(ouID)
	workloadName := componentName + "-workload"

	// Build endpoint map
	endpointMap := make(map[string]gen.WorkloadEndpoint)
	for i, ep := range req.Endpoints {
		name := ep.Name
		if name == "" {
			name = fmt.Sprintf("%s-endpoint-%d", componentName, i)
		}

		epType := gen.WorkloadEndpointTypeHTTP
		if ep.Type != "" {
			epType = gen.WorkloadEndpointType(ep.Type)
		}

		workloadEp := gen.WorkloadEndpoint{
			Port: ep.Port,
			Type: epType,
		}

		if ep.BasePath != "" {
			workloadEp.BasePath = &ep.BasePath
		}

		if len(ep.Visibility) > 0 {
			vis := make([]gen.WorkloadEndpointVisibility, 0, len(ep.Visibility))
			for _, v := range ep.Visibility {
				vis = append(vis, gen.WorkloadEndpointVisibility(v))
			}
			workloadEp.Visibility = &vis
		}

		if ep.Schema != nil && ep.Schema.Content != "" {
			schemaType := ep.Schema.Type
			workloadEp.Schema = &struct {
				Content *string `json:"content,omitempty"`
				Type    *string `json:"type,omitempty"`
			}{
				Content: &ep.Schema.Content,
				Type:    &schemaType,
			}
		}

		endpointMap[name] = workloadEp
	}

	// Env vars and file mounts are deliberately NOT set here. A value on the Workload is
	// inherited by every environment, and a ReleaseBinding's workloadOverrides can replace
	// such a value per environment but cannot remove it — making the inheritance impossible
	// to opt out of. Configuration therefore lives only on the per-environment binding,
	// written by EnsureReleaseAndBinding; the Workload carries just the image and
	// the environment-independent endpoint contract. This mirrors amp-generate-workload,
	// which splits the same two documents for source-built agents.
	workload := gen.CreateWorkloadJSONRequestBody{
		Metadata: gen.ObjectMeta{
			Name:      workloadName,
			Namespace: &namespaceName,
		},
		Spec: &gen.WorkloadSpec{
			Container: &gen.WorkloadContainer{
				Image: req.ImageID,
			},
			Owner: &struct {
				ComponentName string `json:"componentName"`
				ProjectName   string `json:"projectName"`
			}{ComponentName: componentName, ProjectName: projectName},
			Endpoints: &endpointMap,
		},
	}

	resp, err := c.ocClient.CreateWorkloadWithResponse(ctx, namespaceName, workload)
	if err != nil {
		return fmt.Errorf("failed to create kind-sourced agent workload: %w", err)
	}
	if resp.StatusCode() != http.StatusCreated {
		return handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON400: resp.JSON400,
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON500: resp.JSON500,
		})
	}
	return nil
}

func (c *openChoreoClient) Deploy(ctx context.Context, ouID, projectName, componentName string, req DeployRequest) error {
	if err := workloadpolicy.Check(ctx, ouID); err != nil {
		return err
	}
	namespaceName := c.NamespaceFor(ouID)
	// List workloads to find the one for this component
	workloadResp, err := c.ocClient.ListWorkloadsWithResponse(ctx, namespaceName, &gen.ListWorkloadsParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err != nil {
		return fmt.Errorf("failed to list workloads: %w", err)
	}

	if workloadResp.StatusCode() != http.StatusOK {
		return handleErrorResponse(workloadResp.StatusCode(), ErrorResponses{
			JSON401: workloadResp.JSON401,
			JSON403: workloadResp.JSON403,
			JSON404: workloadResp.JSON404,
			JSON500: workloadResp.JSON500,
		})
	}

	if workloadResp.JSON200 == nil || len(workloadResp.JSON200.Items) == 0 {
		return fmt.Errorf("no workload found for component %q: %w", componentName, utils.ErrBuildNotComplete)
	}

	workload := workloadResp.JSON200.Items[0]
	workloadName := workload.Metadata.Name

	// Update the container image
	if workload.Spec == nil {
		workload.Spec = &gen.WorkloadSpec{}
	}
	if workload.Spec.Container == nil {
		workload.Spec.Container = &gen.WorkloadContainer{}
	}

	workload.Spec.Container.Image = req.ImageID

	// Update workload
	updateResp, err := c.ocClient.UpdateWorkloadWithResponse(ctx, namespaceName, workloadName, workload)
	if err != nil {
		return fmt.Errorf("failed to update workload: %w", err)
	}

	if updateResp.StatusCode() != http.StatusOK {
		return handleErrorResponse(updateResp.StatusCode(), ErrorResponses{
			JSON401: updateResp.JSON401,
			JSON403: updateResp.JSON403,
			JSON404: updateResp.JSON404,
			JSON500: updateResp.JSON500,
		})
	}

	// No restartedAt stamp here. The pod rollout is triggered by the write that follows this one —
	// ReplaceReleaseBindingWorkloadOverrides bumps restartedAt in the same update that applies the
	// environment's env vars and file mounts, so the rollout and the config change land together.
	return nil
}

// retryReleaseBindingUpdate runs a Get → mutate → Update cycle on a named ReleaseBinding,
// retrying on resource-version conflicts caused by concurrent controller reconciliation.
// A mutate that leaves the spec unchanged skips the Update entirely.
//
// Both HTTP 409 and HTTP 500 trigger a retry. OpenChoreo currently wraps the
// k8s "object has been modified" conflict as a generic 500 rather than a 409,
// so a strict 409-only policy gives up too early on what is really a stale
// resourceVersion. Retrying 500 here is tactical — fix the real bug upstream in
// OpenChoreo (return 409 for conflicts) and tighten this back to 409-only.
func (c *openChoreoClient) retryReleaseBindingUpdate(
	ctx context.Context,
	namespaceName, bindingName string,
	mutate func(*gen.ReleaseBinding),
) error {
	_, err := c.retryReleaseBindingWrite(ctx, namespaceName, bindingName, mutate)
	return err
}

// retryReleaseBindingWrite is retryReleaseBindingUpdate, and also reports whether an update was
// sent: false when the mutate changed nothing. A caller that must know whether the write
// happened — whether the pods were rolled — reads that.
func (c *openChoreoClient) retryReleaseBindingWrite(
	ctx context.Context,
	namespaceName, bindingName string,
	mutate func(*gen.ReleaseBinding),
) (bool, error) {
	const maxRetries = 3
	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		getResp, err := c.ocClient.GetReleaseBindingWithResponse(ctx, namespaceName, bindingName)
		if err != nil {
			return false, fmt.Errorf("failed to get release binding %q: %w", bindingName, err)
		}
		if getResp.StatusCode() != http.StatusOK {
			return false, handleErrorResponse(getResp.StatusCode(), ErrorResponses{
				JSON401: getResp.JSON401,
				JSON403: getResp.JSON403,
				JSON404: getResp.JSON404,
				JSON500: getResp.JSON500,
			})
		}
		if getResp.JSON200 == nil || getResp.JSON200.Spec == nil {
			return false, fmt.Errorf("empty response from get release binding %q", bindingName)
		}

		binding := getResp.JSON200
		before, beforeErr := json.Marshal(binding.Spec)
		mutate(binding)
		if binding.Spec.State != nil && *binding.Spec.State == gen.ReleaseBindingSpecStateActive && binding.Metadata.Annotations != nil && (*binding.Metadata.Annotations)["cloud.wso2.com/lifecycle-suspended-at"] != "" {
			return false, workloadpolicy.ErrSuspended
		}
		if after, afterErr := json.Marshal(binding.Spec); beforeErr == nil && afterErr == nil && bytes.Equal(before, after) {
			return false, nil // mutate changed nothing; skip the no-op write
		}
		binding.Metadata.Labels = c.withResourceLabels(binding.Metadata.Labels)

		updateResp, err := c.ocClient.UpdateReleaseBindingWithResponse(ctx, namespaceName, bindingName, *binding)
		if err != nil {
			return false, fmt.Errorf("failed to update release binding %s: %w", bindingName, err)
		}
		if updateResp.StatusCode() == http.StatusOK {
			return true, nil
		}
		// 409 Conflict = stale resourceVersion; re-fetch and try again until we hit maxRetries.
		// 500 is included because OpenChoreo currently surfaces conflict errors as a
		// generic Internal Server Error rather than a 409. See the function-level comment.
		if (updateResp.StatusCode() == http.StatusConflict ||
			updateResp.StatusCode() == http.StatusInternalServerError) && attempt < maxRetries {
			slog.Warn("release binding update failed, retrying with fresh version",
				"binding", bindingName, "status", updateResp.StatusCode(), "attempt", attempt, "maxRetries", maxRetries)
			lastErr = fmt.Errorf("status %d on attempt %d", updateResp.StatusCode(), attempt)
			continue
		}
		return false, handleErrorResponse(updateResp.StatusCode(), ErrorResponses{
			JSON401: updateResp.JSON401,
			JSON403: updateResp.JSON403,
			JSON404: updateResp.JSON404,
			JSON500: updateResp.JSON500,
		})
	}
	return false, fmt.Errorf("failed to update release binding %s after %d retries: %w", bindingName, maxRetries, lastErr)
}

// findReleaseBindingForEnv lists release bindings for the named component and returns
// the binding whose Spec.Environment matches env, or (nil, nil) when no such binding exists.
// Returns a wrapped error for RPC failures or non-200 list responses.
//
// Use this helper instead of inlining the same List → loop → match-by-env pattern. Note that
// "no binding" is signalled by a nil return value, not utils.ErrNotFound, because most callers
// want to distinguish "binding does not exist yet" from "the list call failed."
func (c *openChoreoClient) findReleaseBindingForEnv(ctx context.Context, namespaceName, componentName, env string) (*gen.ReleaseBinding, error) {
	return c.findReleaseBinding(ctx, namespaceName, "", componentName, env)
}

// listComponentReleaseBindings lists the release bindings of the named component, in every project and environment.
func (c *openChoreoClient) listComponentReleaseBindings(ctx context.Context, namespaceName, componentName string) ([]gen.ReleaseBinding, error) {
	listResp, err := c.ocClient.ListReleaseBindingsWithResponse(ctx, namespaceName, &gen.ListReleaseBindingsParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list release bindings: %w", err)
	}
	// The lookup serves request paths too, where ErrBadRequest becomes a 400 blaming the caller. The
	// control plane refusing Agent Manager's own list is an internal failure, so only its reason is kept.
	if listResp.JSON400 != nil {
		return nil, fmt.Errorf("unexpected error: status 400: %s", listResp.JSON400.Error)
	}
	if listResp.StatusCode() != http.StatusOK {
		return nil, handleErrorResponse(listResp.StatusCode(), ErrorResponses{
			JSON401: listResp.JSON401,
			JSON403: listResp.JSON403,
			JSON404: listResp.JSON404,
			JSON500: listResp.JSON500,
		})
	}
	if listResp.JSON200 == nil {
		return nil, fmt.Errorf("invalid OpenChoreo response: missing release binding list payload for component %q", componentName)
	}
	return listResp.JSON200.Items, nil
}

// findReleaseBinding lists the component's bindings and picks the one for env. The list is
// keyed by component name alone, so when projectName is non-empty a binding owned by another
// project's same-named component is skipped (spec.owner.projectName).
func (c *openChoreoClient) findReleaseBinding(ctx context.Context, namespaceName, projectName, componentName, env string) (*gen.ReleaseBinding, error) {
	items, err := c.listComponentReleaseBindings(ctx, namespaceName, componentName)
	if err != nil {
		return nil, err
	}
	for i, b := range items {
		if b.Spec == nil || b.Spec.Environment != env {
			continue
		}
		if projectName != "" && b.Spec.Owner.ProjectName != projectName {
			continue
		}
		return &items[i], nil
	}
	return nil, nil //nolint:nilnil // documented sentinel: callers distinguish "no binding" from "list failed"
}

// bumpRestartedAt stamps a fresh restartedAt on the binding's ComponentTypeEnvironmentConfigs,
// which OpenChoreo watches to trigger a pod rollout. Shared by every mutation that needs pods to
// pick up changed secrets/config, so the mechanism lives in exactly one place.
func bumpRestartedAt(rb *gen.ReleaseBinding) {
	if rb.Spec.ComponentTypeEnvironmentConfigs == nil {
		overrides := make(map[string]interface{})
		rb.Spec.ComponentTypeEnvironmentConfigs = &overrides
	}
	(*rb.Spec.ComponentTypeEnvironmentConfigs)["restartedAt"] = time.Now().Format(time.RFC3339Nano)
}

// replaceHealthChecksInComponentTypeConfigs returns a copy of a binding's component-type configs with healthChecks set
// to the given value, or removed when it is nil. A copy, so a map the caller passed in is not
// changed. Nil configs with nil health checks stay nil.
func replaceHealthChecksInComponentTypeConfigs(componentTypeConfigs *map[string]interface{}, healthChecks interface{}) *map[string]interface{} {
	if componentTypeConfigs == nil && healthChecks == nil {
		return nil
	}
	updated := map[string]interface{}{}
	if componentTypeConfigs != nil {
		for k, v := range *componentTypeConfigs {
			updated[k] = v
		}
	}
	if healthChecks == nil {
		delete(updated, "healthChecks")
	} else {
		updated["healthChecks"] = healthChecks
	}
	return &updated
}

// mergeAgentAPIKeySecretRef carries the env-injection trait's agentApiKeySecretRef/Property
// forward from existing into incoming when incoming doesn't already set its own value, so a
// wholesale trait-config replacement can't silently drop it. An empty agentApiKeySecretRef is
// a value too: it marks an environment whose agent API key comes from the agent's env vars,
// and must survive so the trait does not fall back to the path in its parameters. Never mutates existing or incoming
// (or their nested entries): retryReleaseBindingUpdate re-invokes its callback with a freshly
// refetched existing on conflict, and a prior attempt's merge must not leak into that retry.
func mergeAgentAPIKeySecretRef(existing *map[string]interface{}, incoming map[string]interface{}, componentName string) map[string]interface{} {
	if existing == nil {
		return incoming
	}
	envInjKey := componentName + "-" + string(TraitEnvInjection)
	existingCfg, ok := (*existing)[envInjKey].(map[string]interface{})
	if !ok {
		return incoming
	}
	existingRef, ok := existingCfg["agentApiKeySecretRef"].(string)
	if !ok {
		return incoming
	}
	incomingCfg, _ := incoming[envInjKey].(map[string]interface{})
	if _, ok := incomingCfg["agentApiKeySecretRef"].(string); ok {
		return incoming
	}
	merged := make(map[string]interface{}, len(incoming)+1)
	for k, v := range incoming {
		merged[k] = v
	}
	mergedCfg := make(map[string]interface{}, len(incomingCfg)+2)
	for k, v := range incomingCfg {
		mergedCfg[k] = v
	}
	mergedCfg["agentApiKeySecretRef"] = existingRef
	if _, ok := mergedCfg["agentApiKeySecretProperty"]; !ok {
		if existingProperty, ok := existingCfg["agentApiKeySecretProperty"].(string); ok && existingProperty != "" {
			mergedCfg["agentApiKeySecretProperty"] = existingProperty
		}
	}
	merged[envInjKey] = mergedCfg
	return merged
}

// UpdateReleaseBindingTraitConfigs updates traitEnvironmentConfigs AND sets restartedAt on a
// release binding in a single Get→mutate→Update cycle. Both changes go together because the
// only reason to update trait configs is so the gateway/pod picks them up, which requires a
// pod rollout. Splitting them produced races (two separate updates contending on the same
// resourceVersion) without giving callers any control they'd actually use.
// Returns ErrNotFound when no binding exists yet for (component, environment).
// When the merged configs equal the binding's current ones it writes nothing and rolls no pod.
func (c *openChoreoClient) UpdateReleaseBindingTraitConfigs(ctx context.Context, ouID, componentName, environment string, traitConfigs map[string]interface{}, componentTypeConfigs map[string]interface{}) error {
	namespaceName := c.NamespaceFor(ouID)
	binding, err := c.findReleaseBindingForEnv(ctx, namespaceName, componentName, environment)
	if err != nil {
		return err
	}
	if binding == nil {
		return fmt.Errorf("no release binding found for component %q in environment %q: %w", componentName, environment, utils.ErrNotFound)
	}

	var written *gen.ReleaseBinding
	wrote, err := c.retryReleaseBindingWrite(ctx, namespaceName, binding.Metadata.Name, func(rb *gen.ReleaseBinding) {
		written = nil
		merged := mergeAgentAPIKeySecretRef(rb.Spec.TraitEnvironmentConfigs, traitConfigs, componentName)
		mergedCT := mergeComponentTypeConfigs(rb.Spec.ComponentTypeEnvironmentConfigs, componentTypeConfigs)
		if sameConfigs(rb.Spec.TraitEnvironmentConfigs, merged) && sameConfigs(rb.Spec.ComponentTypeEnvironmentConfigs, mergedCT) {
			return // unchanged — no restartedAt bump, so no pod roll
		}
		rb.Spec.TraitEnvironmentConfigs = &merged
		rb.Spec.ComponentTypeEnvironmentConfigs = &mergedCT
		bumpRestartedAt(rb)
		written = rb
	})
	if err == nil && wrote && written != nil {
		recordAgentRestart(ctx, ouID, written, restartChange{kind: restartChangeDeploySettings})
	}
	return err
}

// mergeComponentTypeConfigs overlays incoming onto a copy of existing (e.g. runtimeClassName
// from the env's isolation tier). runtimeClassName is derived wholly from the target
// environment's isolation tier, so incoming is authoritative: when it omits the key (the env
// reverted to the default runc tier) the stale value is cleared, not left behind.
func mergeComponentTypeConfigs(existing *map[string]interface{}, incoming map[string]interface{}) map[string]interface{} {
	merged := make(map[string]interface{})
	if existing != nil {
		for k, v := range *existing {
			merged[k] = v
		}
	}
	for k, v := range incoming {
		merged[k] = v
	}
	if _, ok := incoming["runtimeClassName"]; !ok {
		delete(merged, "runtimeClassName")
	}
	return merged
}

// sameConfigs reports whether current and next serialize identically, treating nil as empty.
func sameConfigs(current *map[string]interface{}, next map[string]interface{}) bool {
	cur := map[string]interface{}{}
	if current != nil {
		cur = *current
	}
	if next == nil {
		next = map[string]interface{}{}
	}
	a, errA := json.Marshal(cur)
	b, errB := json.Marshal(next)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

// EnsureReleaseBindingRuntimeClass idempotently reconciles runtimeClassName on a release
// binding's ComponentTypeEnvironmentConfigs for (component, environment).
//
// Why this exists: the build workflow creates the release binding when a build completes,
// WITHOUT going through the backend's deploy-time config write — it writes the release pin and
// workloadOverrides only, never componentTypeEnvironmentConfigs — so an agent in an isolation-tier
// environment first comes up on the default (runc) runtime. This is called from the deploy-status
// read path to correct that out-of-band binding.
//
// It is strictly idempotent: it writes (and bumps restartedAt once, to roll the warm pods onto the
// isolation node) ONLY when the binding's current runtimeClassName differs from desired. Once
// correct, every subsequent call is a no-op — no write, no restart loop. Returns nil (no-op) when
// desired is empty or the binding does not exist yet (build/auto-deploy not finished).
func (c *openChoreoClient) EnsureReleaseBindingRuntimeClass(ctx context.Context, ouID, componentName, environment, desiredRuntimeClass string) error {
	namespaceName := c.NamespaceFor(ouID)
	binding, err := c.findReleaseBindingForEnv(ctx, namespaceName, componentName, environment)
	if err != nil {
		return err
	}
	if binding == nil {
		return nil // binding not created yet — nothing to reconcile
	}

	var written *gen.ReleaseBinding
	wrote, err := c.retryReleaseBindingWrite(ctx, namespaceName, binding.Metadata.Name, func(rb *gen.ReleaseBinding) {
		written = nil
		// Re-read desired-vs-current from the freshly fetched binding INSIDE the mutation
		// closure (not from the stale outer read) so concurrent callers don't each bump
		// restartedAt off the same pre-image and trigger redundant pod rolls.
		if rb.Spec == nil {
			return
		}
		current := ""
		if rb.Spec.ComponentTypeEnvironmentConfigs != nil {
			if v, ok := (*rb.Spec.ComponentTypeEnvironmentConfigs)["runtimeClassName"].(string); ok {
				current = v
			}
		}
		if current == desiredRuntimeClass {
			return // already correct — leave the binding untouched (no restartedAt bump)
		}
		if rb.Spec.ComponentTypeEnvironmentConfigs == nil {
			overrides := make(map[string]interface{})
			rb.Spec.ComponentTypeEnvironmentConfigs = &overrides
		}
		if desiredRuntimeClass == "" {
			// Reverting to the default (runc) tier: remove the key entirely so the
			// SandboxTemplate renders without runtimeClassName, rather than leaving a
			// stale isolation-tier value behind.
			delete(*rb.Spec.ComponentTypeEnvironmentConfigs, "runtimeClassName")
		} else {
			(*rb.Spec.ComponentTypeEnvironmentConfigs)["runtimeClassName"] = desiredRuntimeClass
		}
		// Bump restartedAt so the SandboxTemplate re-renders and the warm pods roll onto the
		// isolation node. Only runs on correction (current != desired), so there is no restart loop.
		(*rb.Spec.ComponentTypeEnvironmentConfigs)["restartedAt"] = time.Now().Format(time.RFC3339Nano)
		written = rb
	})
	if err == nil && wrote && written != nil {
		recordAgentRestart(ctx, ouID, written, restartChange{kind: restartChangeRuntimeClass})
	}
	return err
}

// SecretSyncRevisionField is the agent-api ComponentType environmentConfigs field that drives the
// force-sync annotation of the secret-env ExternalSecret.
const SecretSyncRevisionField = "secretSyncRevision"

// forceSyncAnnotation is the ExternalSecret annotation the agent-api ComponentType renders from
// secretSyncRevision.
const forceSyncAnnotation = "force-sync"

// ComponentTypeDeclaresEnvironmentConfig reports whether the ComponentType (or ClusterComponentType,
// per the component's own reference) of the component declares field as a property of its
// environmentConfigs schema. OpenChoreo keeps unknown keys in a ReleaseBinding's
// componentTypeEnvironmentConfigs and does not prune or reject them at render time, so a key
// written for an older ComponentType is accepted and silently has no effect; this is the only
// way to tell. Any failure to read the component or the type is returned as an error so callers
// can treat "cannot tell" like "not declared".
func (c *openChoreoClient) ComponentTypeDeclaresEnvironmentConfig(ctx context.Context, ouID, componentName, field string) (bool, error) {
	namespaceName := c.NamespaceFor(ouID)
	compResp, err := c.ocClient.GetComponentWithResponse(ctx, namespaceName, componentName)
	if err != nil {
		return false, fmt.Errorf("failed to get component %q: %w", componentName, err)
	}
	if compResp.StatusCode() != http.StatusOK {
		return false, handleErrorResponse(compResp.StatusCode(), ErrorResponses{
			JSON401: compResp.JSON401,
			JSON403: compResp.JSON403,
			JSON404: compResp.JSON404,
			JSON500: compResp.JSON500,
		})
	}
	if compResp.JSON200 == nil || compResp.JSON200.Spec == nil {
		return false, fmt.Errorf("empty response from get component %q", componentName)
	}

	ref := compResp.JSON200.Spec.ComponentType
	// The name is "{workloadType}/{componentTypeName}".
	ctName := ref.Name
	if idx := strings.LastIndex(ctName, "/"); idx >= 0 {
		ctName = ctName[idx+1:]
	}

	var schema *gen.SchemaSection
	if ref.Kind != nil && *ref.Kind == gen.ComponentSpecComponentTypeKindClusterComponentType {
		ctResp, err := c.ocClient.GetClusterComponentTypeWithResponse(ctx, ctName)
		if err != nil {
			return false, fmt.Errorf("failed to get cluster component type %q: %w", ctName, err)
		}
		if ctResp.StatusCode() != http.StatusOK {
			return false, handleErrorResponse(ctResp.StatusCode(), ErrorResponses{
				JSON401: ctResp.JSON401,
				JSON403: ctResp.JSON403,
				JSON404: ctResp.JSON404,
				JSON500: ctResp.JSON500,
			})
		}
		if ctResp.JSON200 == nil || ctResp.JSON200.Spec == nil {
			return false, fmt.Errorf("empty response from get cluster component type %q", ctName)
		}
		schema = ctResp.JSON200.Spec.EnvironmentConfigs
	} else {
		ctResp, err := c.ocClient.GetComponentTypeWithResponse(ctx, namespaceName, ctName)
		if err != nil {
			return false, fmt.Errorf("failed to get component type %q: %w", ctName, err)
		}
		if ctResp.StatusCode() != http.StatusOK {
			return false, handleErrorResponse(ctResp.StatusCode(), ErrorResponses{
				JSON401: ctResp.JSON401,
				JSON403: ctResp.JSON403,
				JSON404: ctResp.JSON404,
				JSON500: ctResp.JSON500,
			})
		}
		if ctResp.JSON200 == nil || ctResp.JSON200.Spec == nil {
			return false, fmt.Errorf("empty response from get component type %q", ctName)
		}
		schema = ctResp.JSON200.Spec.EnvironmentConfigs
	}

	if schema == nil || schema.OpenAPIV3Schema == nil {
		return false, nil
	}
	props, _ := (*schema.OpenAPIV3Schema)["properties"].(map[string]interface{})
	_, declared := props[field]
	return declared, nil
}

// SetReleaseBindingSecretSyncRevision sets secretSyncRevision on the release binding's
// ComponentTypeEnvironmentConfigs for (component, environment). A changed value makes the
// ComponentType re-render the secret-env ExternalSecret with a new force-sync annotation, which
// makes the external-secrets operator re-fetch the secret at once. It deliberately does NOT bump
// restartedAt: the pod restart is a separate, later write.
//
// No read-back is done: OpenChoreo keeps unknown keys in this map, so a read-back cannot detect a
// ComponentType that lacks the field (callers check that with ComponentTypeDeclaresEnvironmentConfig
// first), and IsSecretSyncRevisionApplied is the real confirmation.
func (c *openChoreoClient) SetReleaseBindingSecretSyncRevision(ctx context.Context, ouID, componentName, environment, revision string) error {
	namespaceName := c.NamespaceFor(ouID)
	binding, err := c.findReleaseBindingForEnv(ctx, namespaceName, componentName, environment)
	if err != nil {
		return err
	}
	if binding == nil {
		return fmt.Errorf("no release binding found for component %q in environment %q: %w", componentName, environment, utils.ErrNotFound)
	}

	return c.retryReleaseBindingUpdate(ctx, namespaceName, binding.Metadata.Name, func(rb *gen.ReleaseBinding) {
		if rb.Spec.ComponentTypeEnvironmentConfigs == nil {
			overrides := make(map[string]interface{})
			rb.Spec.ComponentTypeEnvironmentConfigs = &overrides
		}
		(*rb.Spec.ComponentTypeEnvironmentConfigs)[SecretSyncRevisionField] = revision
	})
}

// IsSecretSyncRevisionApplied reports whether the live ExternalSecrets of the binding's data
// plane resources carry force-sync == revision, i.e. OpenChoreo has re-rendered the binding and
// applied the result. It reads the binding's resource tree, whose nodes hold the live objects.
// True requires at least one ExternalSecret with the annotation and none carrying a different
// non-empty value. It says nothing about whether the external-secrets operator has re-fetched the
// secret since; that is not observable here.
func (c *openChoreoClient) IsSecretSyncRevisionApplied(ctx context.Context, ouID, componentName, environment, revision string) (bool, error) {
	namespaceName := c.NamespaceFor(ouID)
	binding, err := c.findReleaseBindingForEnv(ctx, namespaceName, componentName, environment)
	if err != nil {
		return false, err
	}
	if binding == nil {
		return false, fmt.Errorf("no release binding found for component %q in environment %q: %w", componentName, environment, utils.ErrNotFound)
	}

	resp, err := c.ocClient.GetReleaseBindingK8sResourceTreeWithResponse(ctx, namespaceName, binding.Metadata.Name)
	if err != nil {
		return false, fmt.Errorf("failed to get resource tree of release binding %q: %w", binding.Metadata.Name, err)
	}
	if resp.StatusCode() != http.StatusOK {
		return false, handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON404: resp.JSON404,
			JSON500: resp.JSON500,
		})
	}
	return forceSyncRevisionApplied(resp.JSON200, revision), nil
}

// forceSyncRevisionApplied implements IsSecretSyncRevisionApplied over a resource tree.
func forceSyncRevisionApplied(tree *gen.K8sResourceTreeResponse, revision string) bool {
	if tree == nil || revision == "" {
		return false
	}
	matched := false
	for _, rendered := range tree.RenderedReleases {
		for i := range rendered.Nodes {
			node := &rendered.Nodes[i]
			if node.Kind != "ExternalSecret" {
				continue
			}
			meta, _ := node.Object["metadata"].(map[string]interface{})
			annotations, _ := meta["annotations"].(map[string]interface{})
			got, _ := annotations[forceSyncAnnotation].(string)
			switch got {
			case "":
			case revision:
				matched = true
			default:
				return false
			}
		}
	}
	return matched
}

// ReplaceReleaseBindingWorkloadOverrides replaces the container env vars and file mounts on the
// release binding for the given (component, environment), and sets restartedAt to trigger a
// pod rollout — all in a single Get→mutate→Update cycle.
// Passing nil for envOverrides or fileOverrides leaves that aspect untouched; passing an empty
// slice clears it. Returns ErrNotFound when no binding exists yet.
func (c *openChoreoClient) ReplaceReleaseBindingWorkloadOverrides(ctx context.Context, ouID, componentName, environment string, envOverrides []EnvVar, fileOverrides []FileVar) error {
	namespaceName := c.NamespaceFor(ouID)
	binding, err := c.findReleaseBindingForEnv(ctx, namespaceName, componentName, environment)
	if err != nil {
		return err
	}
	if binding == nil {
		return fmt.Errorf("no release binding found for component %q in environment %q: %w", componentName, environment, utils.ErrNotFound)
	}

	var (
		written     *gen.ReleaseBinding
		beforeEnv   []gen.EnvVar
		beforeFiles []gen.FileVar
	)
	wrote, err := c.retryReleaseBindingWrite(ctx, namespaceName, binding.Metadata.Name, func(rb *gen.ReleaseBinding) {
		beforeEnv, beforeFiles = containerEnv(rb), containerFiles(rb)
		container := &gen.ContainerOverride{}
		if envOverrides != nil {
			envVars := toGenEnvVars(envOverrides)
			container.Env = &envVars
		} else if rb.Spec.WorkloadOverrides != nil && rb.Spec.WorkloadOverrides.Container != nil {
			container.Env = rb.Spec.WorkloadOverrides.Container.Env
		}
		if fileOverrides != nil {
			fileVars := toGenFileVars(fileOverrides)
			container.Files = &fileVars
		} else if rb.Spec.WorkloadOverrides != nil && rb.Spec.WorkloadOverrides.Container != nil {
			container.Files = rb.Spec.WorkloadOverrides.Container.Files
		}
		rb.Spec.WorkloadOverrides = &gen.WorkloadOverrides{Container: container}

		bumpRestartedAt(rb)
		written = rb
	})
	if err == nil && wrote && written != nil {
		added, changed, removed := diffEnvVars(beforeEnv, containerEnv(written))
		recordAgentRestart(ctx, ouID, written, restartChange{
			kind:         restartChangeWorkloadOverrides,
			added:        added,
			changed:      changed,
			removed:      removed,
			changedFiles: diffFileVars(beforeFiles, containerFiles(written)),
		})
	}
	return err
}

// EnsureReleaseAndBinding cuts a ComponentRelease from the component's current state and binds
// it to the given environment, carrying the environment's configuration as the binding's
// workloadOverrides, plus (when non-nil) traitEnvConfigs/componentTypeConfigs. Creates the
// binding when the environment has none, and otherwise repins the existing one, so both an
// agent's first deployment and every redeploy use this one path.
//
// Why this exists: components are created with autoDeploy off, so OpenChoreo's Component
// controller neither cuts releases nor owns the binding. Nothing else notices that the
// Workload's image changed — the ReleaseBinding renders from the frozen workload copy inside
// the pinned ComponentRelease, never from the live Workload — so an image write that is not
// followed by a new release and a repin is invisible to the data plane.
//
// autoDeploy is off because a controller-created binding carries no overrides, and
// configuration must not sit on the shared Workload: a value there is inherited by every
// environment and a binding can replace but never remove it. This is the backend's equivalent
// of amp-generate-workload's Steps 6-7, which do the same for a build.
//
// Call it AFTER every write this deployment makes to the Component and the Workload: the
// release freezes the component's traits, parameters and workload as they are at this moment,
// so anything written afterwards waits for the next release.
//
// traitEnvConfigs/componentTypeConfigs land in this SAME Get→mutate→Update cycle as the release
// pin and the workload overrides, not a follow-up call — mirroring the merge
// UpdateReleaseBindingTraitConfigs below does for the deploy-settings path. A
// second write to the same binding right after this one races its resourceVersion, and OpenChoreo's
// controllers can observe (and successfully apply) two different renders for what is logically one
// deploy, each standing up its own pod. Pass nil for either map to leave that aspect untouched.
//
// The binding name follows the same convention the workflow and the promotion path use:
// <component>-<environment>. Passing nil overrides leaves spec.workloadOverrides unset.
func (c *openChoreoClient) EnsureReleaseAndBinding(
	ctx context.Context, ouID, projectName, componentName, environment string,
	envOverrides []EnvVar, fileOverrides []FileVar,
	traitEnvConfigs map[string]interface{}, componentTypeConfigs map[string]interface{},
) error {
	if err := workloadpolicy.Check(ctx, ouID); err != nil {
		return err
	}
	namespaceName := c.NamespaceFor(ouID)

	// The environment's cell namespace exists only once the project has a
	// ProjectReleaseBinding there; a project created outside Agent Manager may
	// not have one yet. See PublishBuildWorkload.
	if err := c.EnsureProjectReleaseBinding(ctx, ouID, projectName, environment); err != nil {
		return fmt.Errorf("failed to prepare environment %q of project %q: %w", environment, projectName, err)
	}

	// Step 1: cut the release from the component's current state. The name is left to the
	// API server to generate; the response carries it back for the binding to pin.
	releaseResp, err := c.ocClient.GenerateReleaseWithResponse(ctx, namespaceName, componentName,
		gen.GenerateReleaseJSONRequestBody{})
	if err != nil {
		return fmt.Errorf("failed to generate component release for component %q: %w", componentName, err)
	}
	if releaseResp.StatusCode() != http.StatusCreated || releaseResp.JSON201 == nil {
		return handleErrorResponse(releaseResp.StatusCode(), ErrorResponses{
			JSON400: releaseResp.JSON400,
			JSON401: releaseResp.JSON401,
			JSON403: releaseResp.JSON403,
			JSON500: releaseResp.JSON500,
		})
	}
	releaseName := releaseResp.JSON201.Metadata.Name
	if releaseName == "" {
		return fmt.Errorf("component release for %q was created without a name", componentName)
	}

	var workloadOverrides *gen.WorkloadOverrides
	if len(envOverrides) > 0 || len(fileOverrides) > 0 {
		container := &gen.ContainerOverride{}
		if len(envOverrides) > 0 {
			envVars := toGenEnvVars(envOverrides)
			container.Env = &envVars
		}
		if len(fileOverrides) > 0 {
			fileVars := toGenFileVars(fileOverrides)
			container.Files = &fileVars
		}
		workloadOverrides = &gen.WorkloadOverrides{Container: container}
	}

	// Build trait environment configs if provided (same shape PromoteComponent uses).
	var traitConfigs *map[string]interface{}
	if len(traitEnvConfigs) > 0 {
		traitConfigs = &traitEnvConfigs
	}

	// Build component type environment configs (e.g. runtimeClassName from the env's isolation tier).
	// Checked for nil, not emptiness: buildComponentTypeEnvConfigs returns a non-nil empty map for
	// the default runc tier specifically so the merge below clears a stale runtimeClassName — an
	// emptiness check would treat that as "nothing to write" and leave the stale value in place.
	var ctConfigs *map[string]interface{}
	if componentTypeConfigs != nil {
		ctConfigs = &componentTypeConfigs
	}

	// Step 2: bind the release to the environment. A binding usually already exists — every
	// redeploy comes through here, and so does an agent recreated over a previous one — so
	// update rather than fail on that path; retryReleaseBindingUpdate re-reads per attempt, as
	// the backend races other writers of this same binding (MCP env vars, runtime class) and
	// the build workflow, which repins this same field at the end of a build.
	activeState := gen.ReleaseBindingSpecStateActive
	bindingName := componentName + "-" + environment
	existing, err := c.findReleaseBindingForEnv(ctx, namespaceName, componentName, environment)
	if err != nil {
		return fmt.Errorf("failed to look up release binding for component %q in environment %q: %w",
			componentName, environment, err)
	}
	if existing != nil {
		return c.retryReleaseBindingUpdate(ctx, namespaceName, existing.Metadata.Name, func(rb *gen.ReleaseBinding) {
			rb.Spec.ReleaseName = &releaseName
			// Assigned unconditionally: the caller's configuration is authoritative for
			// this environment, so an empty one (nil here) must clear whatever a previous
			// binding held rather than leaving it in force. Unlike
			// ReplaceReleaseBindingWorkloadOverrides, this is not a partial edit.
			rb.Spec.WorkloadOverrides = workloadOverrides
			// Force the binding back to Active. An agent undeployed via UpdateDeploymentState
			// leaves this at Undeploy, and the read feeding this mutator round-trips it, so a binding
			// adopted here would pin the release and carry the overrides while the data plane
			// tore the resources down — with nothing in the response signalling it. Both callers
			// are explicit deploy intents, so deploying an undeployed agent should redeploy it.
			rb.Spec.State = &activeState
			if traitConfigs != nil {
				merged := mergeAgentAPIKeySecretRef(rb.Spec.TraitEnvironmentConfigs, *traitConfigs, componentName)
				rb.Spec.TraitEnvironmentConfigs = &merged
			}
			if ctConfigs != nil {
				if rb.Spec.ComponentTypeEnvironmentConfigs == nil {
					empty := map[string]interface{}{}
					rb.Spec.ComponentTypeEnvironmentConfigs = &empty
				}
				for k, v := range *ctConfigs {
					(*rb.Spec.ComponentTypeEnvironmentConfigs)[k] = v
				}
				// runtimeClassName is derived wholly from the target environment's isolation
				// tier, so the incoming configs are authoritative: when they omit it (the env
				// reverted to the default runc tier) the stale value must be cleared.
				if _, ok := (*ctConfigs)["runtimeClassName"]; !ok {
					delete(*rb.Spec.ComponentTypeEnvironmentConfigs, "runtimeClassName")
				}
				// healthChecks belong to the build this binding now runs. The caller sends the
				// build's checks to replace the old ones (copied above), an explicit nil to clear
				// an earlier build's (the build has none), or nothing to keep them unchanged
				// (the build couldn't be looked up).
				if value, ok := (*ctConfigs)["healthChecks"]; ok && value == nil {
					delete(*rb.Spec.ComponentTypeEnvironmentConfigs, "healthChecks")
				}
			}
			// Must run after the ComponentTypeEnvironmentConfigs merge above, which would
			// otherwise leave a stale restartedAt untouched rather than bumping it.
			bumpRestartedAt(rb)
		})
	}

	// A new binding has no earlier build's health checks to clear, so an explicit nil (the
	// build has none) is left out of the create rather than sent as null. ctConfigs itself is
	// kept as is for the 409 adoption below, where the nil still clears the existing binding's.
	createCTConfigs := ctConfigs
	if ctConfigs != nil {
		if value, ok := (*ctConfigs)["healthChecks"]; ok && value == nil {
			createCTConfigs = replaceHealthChecksInComponentTypeConfigs(ctConfigs, nil)
		}
	}

	createBody := gen.CreateReleaseBindingJSONRequestBody{
		Metadata: gen.ObjectMeta{
			Name:      bindingName,
			Namespace: &namespaceName,
			Labels:    c.withResourceLabels(nil),
		},
		Spec: &gen.ReleaseBindingSpec{
			Environment: environment,
			ReleaseName: &releaseName,
			// spec.state is left unset: the ReleaseBinding CRD defaults it to Active
			// (+kubebuilder:default=Active), so a create needs no opinion here. The update
			// paths above do set it, because defaulting cannot help an existing binding
			// whose state round-trips through the read.
			WorkloadOverrides:               workloadOverrides,
			TraitEnvironmentConfigs:         traitConfigs,
			ComponentTypeEnvironmentConfigs: createCTConfigs,
			Owner: struct {
				ComponentName string `json:"componentName"`
				ProjectName   string `json:"projectName"`
			}{
				ComponentName: componentName,
				ProjectName:   projectName,
			},
		},
	}

	createResp, err := c.ocClient.CreateReleaseBindingWithResponse(ctx, namespaceName, createBody)
	if err != nil {
		return fmt.Errorf("failed to create release binding for component %q: %w", componentName, err)
	}
	// A concurrent writer can win the create; adopt the binding it made rather than failing
	// the agent creation, mirroring the workflow's 409 handling.
	if createResp.StatusCode() == http.StatusConflict {
		return c.retryReleaseBindingUpdate(ctx, namespaceName, bindingName, func(rb *gen.ReleaseBinding) {
			rb.Spec.ReleaseName = &releaseName
			// Assigned unconditionally: the caller's configuration is authoritative for
			// this environment, so an empty one (nil here) must clear whatever a previous
			// binding held rather than leaving it in force. Unlike
			// ReplaceReleaseBindingWorkloadOverrides, this is not a partial edit.
			rb.Spec.WorkloadOverrides = workloadOverrides
			// Force the binding back to Active. An agent undeployed via UpdateDeploymentState
			// leaves this at Undeploy, and the read feeding this mutator round-trips it, so a binding
			// adopted here would pin the release and carry the overrides while the data plane
			// tore the resources down — with nothing in the response signalling it. Both callers
			// are explicit deploy intents, so deploying an undeployed agent should redeploy it.
			rb.Spec.State = &activeState
			if traitConfigs != nil {
				merged := mergeAgentAPIKeySecretRef(rb.Spec.TraitEnvironmentConfigs, *traitConfigs, componentName)
				rb.Spec.TraitEnvironmentConfigs = &merged
			}
			if ctConfigs != nil {
				if rb.Spec.ComponentTypeEnvironmentConfigs == nil {
					empty := map[string]interface{}{}
					rb.Spec.ComponentTypeEnvironmentConfigs = &empty
				}
				for k, v := range *ctConfigs {
					(*rb.Spec.ComponentTypeEnvironmentConfigs)[k] = v
				}
				if _, ok := (*ctConfigs)["runtimeClassName"]; !ok {
					delete(*rb.Spec.ComponentTypeEnvironmentConfigs, "runtimeClassName")
				}
				// As above: an explicit nil clears an earlier build's health checks.
				if value, ok := (*ctConfigs)["healthChecks"]; ok && value == nil {
					delete(*rb.Spec.ComponentTypeEnvironmentConfigs, "healthChecks")
				}
			}
			bumpRestartedAt(rb)
		})
	}
	if createResp.StatusCode() != http.StatusCreated {
		return handleErrorResponse(createResp.StatusCode(), ErrorResponses{
			JSON400: createResp.JSON400,
			JSON401: createResp.JSON401,
			JSON403: createResp.JSON403,
			JSON500: createResp.JSON500,
		})
	}

	return nil
}

// PromoteComponent promotes a component from sourceEnvironment to targetEnvironment.
// It finds the release name deployed in the source environment, then creates or updates
// a release binding in the target environment using the naming convention {componentName}-{targetEnv}.
func (c *openChoreoClient) PromoteComponent(ctx context.Context, ouID, projectName, componentName, sourceEnvironment, targetEnvironment string, envOverrides []EnvVar, fileOverrides []FileVar, traitEnvConfigs map[string]interface{}, componentTypeConfigs map[string]interface{}) error {
	if err := workloadpolicy.Check(ctx, ouID); err != nil {
		return err
	}
	namespaceName := c.NamespaceFor(ouID)
	// Step 1: List release bindings for the component to find the source release name
	bindingsResp, err := c.ocClient.ListReleaseBindingsWithResponse(ctx, namespaceName, &gen.ListReleaseBindingsParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err != nil {
		return fmt.Errorf("failed to list release bindings: %w", err)
	}
	if bindingsResp.StatusCode() != http.StatusOK {
		return handleErrorResponse(bindingsResp.StatusCode(), ErrorResponses{
			JSON401: bindingsResp.JSON401,
			JSON403: bindingsResp.JSON403,
			JSON500: bindingsResp.JSON500,
		})
	}

	// Step 2: Find the release name deployed in the source environment, and the health checks
	// of the build it runs: they belong to that build, so they travel with it to the target
	// whatever the caller chose for the environment's own configuration.
	var sourceReleaseName string
	var sourceHealthChecks interface{}
	if bindingsResp.JSON200 != nil {
		for _, b := range bindingsResp.JSON200.Items {
			if b.Spec == nil {
				continue
			}
			if b.Spec.Environment == sourceEnvironment {
				if b.Spec.ReleaseName == nil || *b.Spec.ReleaseName == "" {
					return fmt.Errorf("no release found in source environment %s: %w", sourceEnvironment, utils.ErrNotFound)
				}
				sourceReleaseName = *b.Spec.ReleaseName
				if b.Spec.ComponentTypeEnvironmentConfigs != nil {
					sourceHealthChecks = (*b.Spec.ComponentTypeEnvironmentConfigs)["healthChecks"]
				}
				break
			}
		}
	}

	if sourceReleaseName == "" {
		return fmt.Errorf("no release binding found for component %s in source environment %s: %w", componentName, sourceEnvironment, utils.ErrNotFound)
	}

	// Step 3: Check if a release binding already exists in the target environment
	// Release binding names follow the convention: {componentName}-{targetEnvironment}
	targetBindingName := fmt.Sprintf("%s-%s", componentName, targetEnvironment)
	getResp, err := c.ocClient.GetReleaseBindingWithResponse(ctx, namespaceName, targetBindingName)
	if err != nil {
		return fmt.Errorf("failed to check target release binding: %w", err)
	}

	// Build workload overrides if env/file overrides are provided.
	// Nil means "the caller supplied nothing"; an empty slice means "this environment has none"
	// and must still be written, so the target does not silently inherit the component-wide base.
	var workloadOverrides *gen.WorkloadOverrides
	if envOverrides != nil || fileOverrides != nil {
		container := &gen.ContainerOverride{}
		if envOverrides != nil {
			envVars := toGenEnvVars(envOverrides)
			container.Env = &envVars
		}
		if fileOverrides != nil {
			fileVars := toGenFileVars(fileOverrides)
			container.Files = &fileVars
		}
		workloadOverrides = &gen.WorkloadOverrides{Container: container}
	}

	// Build trait environment configs if provided
	var traitConfigs *map[string]interface{}
	if len(traitEnvConfigs) > 0 {
		traitConfigs = &traitEnvConfigs
	}

	// Build component type environment configs (e.g. runtimeClassName from the env's isolation tier).
	var ctConfigs *map[string]interface{}
	if len(componentTypeConfigs) > 0 {
		ctConfigs = &componentTypeConfigs
	}

	// Step 4: Create or update the release binding in the target environment
	if getResp.StatusCode() == http.StatusOK && getResp.JSON200 != nil && getResp.JSON200.Spec != nil {
		activeState := gen.ReleaseBindingSpecStateActive
		incomingTraitConfigs := map[string]interface{}{}
		if traitConfigs != nil {
			incomingTraitConfigs = *traitConfigs
		}
		if err := c.retryReleaseBindingUpdate(ctx, namespaceName, targetBindingName, func(binding *gen.ReleaseBinding) {
			binding.Spec.ReleaseName = &sourceReleaseName
			binding.Spec.State = &activeState
			// Always replace overrides on re-promotion so a clean source environment
			// clears any stale target-specific env vars, file mounts, or trait configs.
			binding.Spec.WorkloadOverrides = workloadOverrides
			merged := mergeAgentAPIKeySecretRef(binding.Spec.TraitEnvironmentConfigs, incomingTraitConfigs, componentName)
			if len(merged) > 0 {
				binding.Spec.TraitEnvironmentConfigs = &merged
			} else {
				binding.Spec.TraitEnvironmentConfigs = traitConfigs
			}
			if ctConfigs != nil {
				binding.Spec.ComponentTypeEnvironmentConfigs = ctConfigs
			}
			// Set the target's health checks to those of the build it now runs (the source's), or
			// remove them when the source has none. Must come after the line above, which for a
			// gVisor target replaces all of the target's settings and would otherwise drop them.
			binding.Spec.ComponentTypeEnvironmentConfigs = replaceHealthChecksInComponentTypeConfigs(binding.Spec.ComponentTypeEnvironmentConfigs, sourceHealthChecks)
			// Force a pod rollout, for the same reason Deploy does: a re-promotion
			// whose source release and resolved overrides are unchanged writes back a
			// byte-identical spec, which Kubernetes treats as a no-op — no reconcile,
			// no rollout — while the API and the audit record both report a successful
			// promote. That silence also hides the fresh agent API key minted on every
			// promote: it is written to a fixed secret location, so the reference in
			// the spec never changes and the pod keeps serving the old key.
			// Must come after the ctConfigs assignment above, which replaces the map
			// holding restartedAt wholesale and would otherwise drop the stamp.
			bumpRestartedAt(binding)
		}); err != nil {
			return err
		}
	} else {
		// Create new release binding in target environment
		activeState := gen.ReleaseBindingSpecStateActive
		createBody := gen.CreateReleaseBindingJSONRequestBody{
			Metadata: gen.ObjectMeta{
				Name:      targetBindingName,
				Namespace: &namespaceName,
				Labels:    c.withResourceLabels(nil),
			},
			Spec: &gen.ReleaseBindingSpec{
				Environment:                     targetEnvironment,
				ReleaseName:                     &sourceReleaseName,
				State:                           &activeState,
				WorkloadOverrides:               workloadOverrides,
				TraitEnvironmentConfigs:         traitConfigs,
				ComponentTypeEnvironmentConfigs: replaceHealthChecksInComponentTypeConfigs(ctConfigs, sourceHealthChecks),
				Owner: struct {
					ComponentName string `json:"componentName"`
					ProjectName   string `json:"projectName"`
				}{
					ComponentName: componentName,
					ProjectName:   projectName,
				},
			},
		}

		createResp, err := c.ocClient.CreateReleaseBindingWithResponse(ctx, namespaceName, createBody)
		if err != nil {
			return fmt.Errorf("failed to create release binding in target environment: %w", err)
		}
		if createResp.StatusCode() != http.StatusCreated {
			return handleErrorResponse(createResp.StatusCode(), ErrorResponses{
				JSON400: createResp.JSON400,
				JSON401: createResp.JSON401,
				JSON403: createResp.JSON403,
				JSON500: createResp.JSON500,
			})
		}
	}

	return nil
}

// GetSourceEnvWorkloadOverrides returns the effective env vars and file mounts for the source
// environment by merging the Workload CR (base) with the source release binding's WorkloadOverrides
// (per-env overrides). When the same key exists in both, the binding override takes precedence.
func (c *openChoreoClient) GetSourceEnvWorkloadOverrides(ctx context.Context, ouID, componentName, sourceEnvironment string) ([]EnvVar, []FileVar, error) {
	namespaceName := c.NamespaceFor(ouID)
	// Build maps to hold the merged result; overrides win on key conflict.
	envMap := make(map[string]EnvVar)
	fileMap := make(map[string]FileVar)

	// Step 1: Seed with base env vars from the Workload CR (apply to all environments).
	workloadResp, err := c.ocClient.ListWorkloadsWithResponse(ctx, namespaceName, &gen.ListWorkloadsParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list workloads: %w", err)
	}
	if workloadResp.StatusCode() != http.StatusOK {
		return nil, nil, handleErrorResponse(workloadResp.StatusCode(), ErrorResponses{
			JSON401: workloadResp.JSON401,
			JSON403: workloadResp.JSON403,
			JSON500: workloadResp.JSON500,
		})
	}
	if workloadResp.JSON200 != nil && len(workloadResp.JSON200.Items) > 0 {
		wl := workloadResp.JSON200.Items[0]
		if wl.Spec != nil && wl.Spec.Container != nil {
			if wl.Spec.Container.Env != nil {
				for _, e := range *wl.Spec.Container.Env {
					envMap[e.Key] = genEnvVarToClient(e)
				}
			}
			if wl.Spec.Container.Files != nil {
				for _, f := range *wl.Spec.Container.Files {
					fileMap[f.Key] = genFileVarToClient(f)
				}
			}
		}
	}

	// Step 2: Apply per-env overrides from the source release binding (override wins).
	bindingsResp, err := c.ocClient.ListReleaseBindingsWithResponse(ctx, namespaceName, &gen.ListReleaseBindingsParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list release bindings: %w", err)
	}
	if bindingsResp.StatusCode() != http.StatusOK {
		return nil, nil, handleErrorResponse(bindingsResp.StatusCode(), ErrorResponses{
			JSON401: bindingsResp.JSON401,
			JSON403: bindingsResp.JSON403,
			JSON500: bindingsResp.JSON500,
		})
	}
	if bindingsResp.JSON200 != nil {
		for _, b := range bindingsResp.JSON200.Items {
			if b.Spec == nil || b.Spec.Environment != sourceEnvironment {
				continue
			}
			if b.Spec.WorkloadOverrides != nil && b.Spec.WorkloadOverrides.Container != nil {
				container := b.Spec.WorkloadOverrides.Container
				if container.Env != nil {
					for _, e := range *container.Env {
						envMap[e.Key] = genEnvVarToClient(e)
					}
				}
				if container.Files != nil {
					for _, f := range *container.Files {
						fileMap[f.Key] = genFileVarToClient(f)
					}
				}
			}
			break
		}
	}

	// Convert maps to slices.
	envVars := make([]EnvVar, 0, len(envMap))
	for _, ev := range envMap {
		envVars = append(envVars, ev)
	}
	fileVars := make([]FileVar, 0, len(fileMap))
	for _, fv := range fileMap {
		fileVars = append(fileVars, fv)
	}
	return envVars, fileVars, nil
}

// genEnvVarToClient converts a gen.EnvVar to the client EnvVar type.
func genEnvVarToClient(e gen.EnvVar) EnvVar {
	ev := EnvVar{Key: e.Key}
	if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil &&
		e.ValueFrom.SecretKeyRef.Name != nil && e.ValueFrom.SecretKeyRef.Key != nil {
		ev.ValueFrom = &EnvVarValueFrom{
			SecretKeyRef: &SecretKeyRef{
				Name: *e.ValueFrom.SecretKeyRef.Name,
				Key:  *e.ValueFrom.SecretKeyRef.Key,
			},
		}
	} else if e.Value != nil {
		ev.Value = *e.Value
	}
	return ev
}

// genFileVarToClient converts a gen.FileVar to the client FileVar type.
func genFileVarToClient(f gen.FileVar) FileVar {
	fv := FileVar{Key: f.Key, MountPath: f.MountPath}
	if f.ValueFrom != nil && f.ValueFrom.SecretKeyRef != nil &&
		f.ValueFrom.SecretKeyRef.Name != nil && f.ValueFrom.SecretKeyRef.Key != nil {
		fv.ValueFrom = &EnvVarValueFrom{
			SecretKeyRef: &SecretKeyRef{
				Name: *f.ValueFrom.SecretKeyRef.Name,
				Key:  *f.ValueFrom.SecretKeyRef.Key,
			},
		}
	} else if f.Value != nil {
		fv.Value = *f.Value
	}
	return fv
}

// toGenEnvVars converts client EnvVar slice to gen EnvVar slice
func toGenEnvVars(envVars []EnvVar) []gen.EnvVar {
	result := make([]gen.EnvVar, len(envVars))
	for i, env := range envVars {
		genEnv := gen.EnvVar{Key: env.Key}
		if env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
			secretName := env.ValueFrom.SecretKeyRef.Name
			secretKey := env.ValueFrom.SecretKeyRef.Key
			genEnv.ValueFrom = &gen.EnvVarValueFrom{
				SecretKeyRef: &struct {
					Key  *string `json:"key,omitempty"`
					Name *string `json:"name,omitempty"`
				}{Name: &secretName, Key: &secretKey},
			}
		} else {
			v := env.Value
			genEnv.Value = &v
		}
		result[i] = genEnv
	}
	return result
}

// toGenFileVars converts client FileVar slice to gen FileVar slice
func toGenFileVars(fileVars []FileVar) []gen.FileVar {
	result := make([]gen.FileVar, len(fileVars))
	for i, f := range fileVars {
		genFile := gen.FileVar{Key: f.Key, MountPath: f.MountPath}
		if f.ValueFrom != nil && f.ValueFrom.SecretKeyRef != nil {
			secretName := f.ValueFrom.SecretKeyRef.Name
			secretKey := f.ValueFrom.SecretKeyRef.Key
			genFile.ValueFrom = &gen.EnvVarValueFrom{
				SecretKeyRef: &struct {
					Key  *string `json:"key,omitempty"`
					Name *string `json:"name,omitempty"`
				}{Name: &secretName, Key: &secretKey},
			}
		} else {
			v := f.Value
			genFile.Value = &v
		}
		result[i] = genFile
	}
	return result
}

func (c *openChoreoClient) GetDeployments(ctx context.Context, ouID, pipelineName, projectName, componentName string) ([]*models.DeploymentResponse, error) {
	namespaceName := c.NamespaceFor(ouID)
	// Get the deployment pipeline for environment ordering
	pipeline, err := c.GetProjectDeploymentPipeline(ctx, namespaceName, projectName)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment pipeline: %w", err)
	}

	// Get all environments for display names
	environments, err := c.ListEnvironments(ctx, namespaceName)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}

	// Create environment order based on the deployment pipeline
	environmentOrder := buildEnvironmentOrder(pipeline.PromotionPaths)

	// Get release bindings for the component
	bindingsResp, err := c.ocClient.ListReleaseBindingsWithResponse(ctx, namespaceName, &gen.ListReleaseBindingsParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list release bindings: %w", err)
	}

	if bindingsResp.StatusCode() != http.StatusOK {
		return nil, handleErrorResponse(bindingsResp.StatusCode(), ErrorResponses{
			JSON401: bindingsResp.JSON401,
			JSON403: bindingsResp.JSON403,
			JSON404: bindingsResp.JSON404,
			JSON500: bindingsResp.JSON500,
		})
	}

	// Create a map of release bindings by environment for quick lookup
	releaseBindingMap := make(map[string]*gen.ReleaseBinding)
	if bindingsResp.JSON200 != nil {
		for i := range bindingsResp.JSON200.Items {
			binding := &bindingsResp.JSON200.Items[i]
			if binding.Spec != nil {
				releaseBindingMap[binding.Spec.Environment] = binding
			}
		}
	}

	// Create environment map for quick lookup
	environmentMap := make(map[string]*models.EnvironmentResponse)
	for _, env := range environments {
		environmentMap[env.Name] = env
	}

	// Fetch workload to get endpoint visibility and schema info
	workloadEndpoints := make(map[string]*gen.WorkloadEndpoint)
	var liveWorkloadContainerImage string
	workloadResp, err := c.ocClient.ListWorkloadsWithResponse(ctx, namespaceName, &gen.ListWorkloadsParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err == nil && workloadResp.StatusCode() == http.StatusOK && workloadResp.JSON200 != nil && len(workloadResp.JSON200.Items) > 0 {
		workload := workloadResp.JSON200.Items[0]
		if workload.Spec != nil && workload.Spec.Container != nil && workload.Spec.Container.Image != "" {
			liveWorkloadContainerImage = workload.Spec.Container.Image
		}
		if workload.Spec != nil && workload.Spec.Endpoints != nil {
			for name, ep := range *workload.Spec.Endpoints {
				epCopy := ep
				workloadEndpoints[name] = &epCopy
			}
		}
	}

	// List all ComponentReleases for the component and create a map by release name
	componentReleaseMap := make(map[string]*gen.ComponentRelease)
	releasesResp, err := c.ocClient.ListComponentReleasesWithResponse(ctx, namespaceName, &gen.ListComponentReleasesParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err == nil && releasesResp.StatusCode() == http.StatusOK && releasesResp.JSON200 != nil {
		for i := range releasesResp.JSON200.Items {
			release := &releasesResp.JSON200.Items[i]
			componentReleaseMap[release.Metadata.Name] = release
		}
	}

	// Construct deployment details in the order defined by the pipeline
	var deploymentDetails []*models.DeploymentResponse
	for _, envName := range environmentOrder {
		// Find promotion target environment for this environment
		promotionTargetEnv := findPromotionTargetEnvironment(envName, pipeline.PromotionPaths, environmentMap)

		if releaseBinding, exists := releaseBindingMap[envName]; exists {
			// Look up the ComponentRelease from the map using the release name from the binding
			var componentRelease *gen.ComponentRelease
			if releaseBinding.Spec.ReleaseName != nil && *releaseBinding.Spec.ReleaseName != "" {
				componentRelease = componentReleaseMap[*releaseBinding.Spec.ReleaseName]
			}

			// Only bindings that would otherwise report "active" need the extra
			// resource-tree lookup; every other status is already accurate without it.
			var runtime runtimeReplicaState
			if determineDeploymentStatus(releaseBinding, runtimeReplicaState{}) == DeploymentStatusActive {
				runtime = c.fetchRuntimeReplicaState(ctx, namespaceName, releaseBinding.Metadata.Name)
			}

			deploymentDetail, err := toDeploymentDetailsResponse(releaseBinding, componentRelease, environmentMap, promotionTargetEnv, workloadEndpoints, liveWorkloadContainerImage, runtime)
			if err != nil {
				return nil, fmt.Errorf("failed to build deployment details for environment %s: %w", envName, err)
			}
			deploymentDetails = append(deploymentDetails, deploymentDetail)
		} else {
			var displayName, envUUID string
			if env, envExists := environmentMap[envName]; envExists {
				displayName, envUUID = env.DisplayName, env.UUID
			}

			deploymentDetails = append(deploymentDetails, &models.DeploymentResponse{
				Environment:                envName,
				EnvironmentUUID:            envUUID,
				EnvironmentDisplayName:     displayName,
				PromotionTargetEnvironment: promotionTargetEnv,
				Status:                     DeploymentStatusNotDeployed,
				Endpoints:                  []models.Endpoint{},
			})
		}
	}

	// For kind-sourced agents (no release bindings — they use the workload model directly),
	// synthesize a deployment entry from the live workload.
	if len(releaseBindingMap) == 0 && liveWorkloadContainerImage != "" {
		if len(deploymentDetails) > 0 {
			deploymentDetails[0].Status = DeploymentStatusActive
			deploymentDetails[0].ImageId = liveWorkloadContainerImage
		} else {
			deploymentDetails = []*models.DeploymentResponse{{
				Status:    DeploymentStatusActive,
				ImageId:   liveWorkloadContainerImage,
				Endpoints: []models.Endpoint{},
			}}
		}
	}

	return deploymentDetails, nil
}

// FindFirstEnvironment returns the name of the first (source/dev) environment
// from the deployment pipeline promotion paths, or "" if none.
func FindFirstEnvironment(promotionPaths []models.PromotionPath) string {
	order := PipelineEnvironments(promotionPaths)
	if len(order) == 0 {
		return ""
	}
	return order[0]
}

// ListAgentDeploymentStates lists the release bindings of the given agents (component names,
// unique in the namespace) and turns each into the agent's status and last deploy time in that
// environment. Only the agents' bindings are read: OpenChoreo labels every binding with its
// component (openchoreo.dev/component), so Kubernetes filters by that label, a batch of names
// at a time, and bindings of other components in the namespace are never read. The status
// comes from the binding alone (no runtime state lookup), so the cost grows with the number of
// agents' bindings, not with calls per agent.
func (c *openChoreoClient) ListAgentDeploymentStates(ctx context.Context, ouID string, agentNames []string) ([]models.AgentDeploymentState, error) {
	namespaceName := c.NamespaceFor(ouID)
	batches := slices.Collect(slices.Chunk(agentNames, agentNamesPerBindingQuery))
	results := make([][]models.AgentDeploymentState, len(batches))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(maxConcurrentBindingQueries)
	for i, names := range batches {
		labelSelector := gen.LabelSelectorParam(componentLabelKey + " in (" + strings.Join(names, ",") + ")")
		g.Go(func() error {
			states, err := c.listDeploymentStatesMatching(gctx, namespaceName, labelSelector)
			results[i] = states
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return slices.Concat(results...), nil
}

// listDeploymentStatesMatching lists the release bindings that match the label selector,
// following the cursor, and fails rather than return part of the set.
func (c *openChoreoClient) listDeploymentStatesMatching(
	ctx context.Context, namespaceName string, labelSelector gen.LabelSelectorParam,
) ([]models.AgentDeploymentState, error) {
	states := []models.AgentDeploymentState{}
	var cursor *gen.CursorParam
	seen := map[string]bool{}
	for page := 0; page < maxListPages; page++ {
		resp, err := c.ocClient.ListReleaseBindingsWithResponse(ctx, namespaceName, &gen.ListReleaseBindingsParams{
			LabelSelector: &labelSelector,
			Limit:         &defaultListLimit,
			Cursor:        cursor,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to list release bindings: %w", err)
		}
		if resp.StatusCode() != http.StatusOK {
			return nil, handleErrorResponse(resp.StatusCode(), ErrorResponses{
				JSON401: resp.JSON401,
				JSON403: resp.JSON403,
				JSON404: resp.JSON404,
				JSON500: resp.JSON500,
			})
		}
		if resp.JSON200 == nil {
			// No list body is an empty namespace only on the first page; on a later one the
			// list was cut short, and returning part of it would hide deployments.
			if page == 0 {
				return states, nil
			}
			return nil, fmt.Errorf("failed to list release bindings: page %d returned no binding list", page+1)
		}

		for i := range resp.JSON200.Items {
			binding := &resp.JSON200.Items[i]
			if binding.Spec == nil {
				continue
			}
			state := models.AgentDeploymentState{
				ProjectName:     binding.Spec.Owner.ProjectName,
				AgentName:       binding.Spec.Owner.ComponentName,
				EnvironmentName: binding.Spec.Environment,
				// An empty runtime state means "not looked up": the status follows the
				// binding's own conditions (see runtimeReplicaState).
				Status: determineDeploymentStatus(binding, runtimeReplicaState{}),
			}
			if t := getLastDeployedTime(binding); !t.IsZero() {
				state.LastDeployedAt = &t
			}
			states = append(states, state)
		}

		nextCursor := resp.JSON200.Pagination.NextCursor
		if nextCursor == nil || *nextCursor == "" {
			return states, nil
		}
		// A cursor already followed would list the same bindings again, round and round.
		if seen[*nextCursor] {
			return nil, fmt.Errorf("failed to list release bindings: pagination cursor %q repeated", *nextCursor)
		}
		seen[*nextCursor] = true
		next := gen.CursorParam(*nextCursor)
		cursor = &next
	}
	// Still more pages after the cap: the set is incomplete, so fail rather than show some
	// agents as not deployed.
	return nil, fmt.Errorf("failed to list release bindings: more than %d pages", maxListPages)
}

// PipelineEnvironments returns every environment the deployment pipeline covers, in
// promotion order (first/dev first). Callers that must provision an agent for the whole
// pipeline rather than just its entry point use this — configuring only the first
// environment leaves the higher ones with no configuration to promote into.
func PipelineEnvironments(promotionPaths []models.PromotionPath) []string {
	return buildEnvironmentOrder(promotionPaths)
}

// buildEnvironmentOrder creates an ordered list of environments based on promotion paths
func buildEnvironmentOrder(promotionPaths []models.PromotionPath) []string {
	if len(promotionPaths) == 0 {
		return []string{}
	}

	var order []string
	visited := make(map[string]bool)

	// Start with source environments
	for _, path := range promotionPaths {
		if !visited[path.SourceEnvironmentRef] {
			order = append(order, path.SourceEnvironmentRef)
			visited[path.SourceEnvironmentRef] = true
		}

		// Add target environments
		for _, target := range path.TargetEnvironmentRefs {
			if !visited[target.Name] {
				order = append(order, target.Name)
				visited[target.Name] = true
			}
		}
	}

	return order
}

// IsDeploymentInProgress checks whether the release binding for the given component and environment
// has a deployment currently in progress (ResourcesReady condition with ResourcesProgressing reason).
func (c *openChoreoClient) IsDeploymentInProgress(ctx context.Context, ouID, componentName, environment string) (bool, error) {
	namespaceName := c.NamespaceFor(ouID)
	resp, err := c.ocClient.ListReleaseBindingsWithResponse(ctx, namespaceName, &gen.ListReleaseBindingsParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err != nil {
		return false, fmt.Errorf("failed to list release bindings: %w", err)
	}

	if resp.StatusCode() != http.StatusOK {
		return false, handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON500: resp.JSON500,
		})
	}

	if resp.JSON200 == nil {
		return false, nil
	}

	// Find the release binding for the target environment
	for i := range resp.JSON200.Items {
		binding := &resp.JSON200.Items[i]
		if binding.Spec != nil && binding.Spec.Environment == environment {
			// Deliberately binding-only: this guards against concurrent *rollouts*, and
			// callers abort the deploy when it reports true. Counting a booting pod as
			// in-progress here would block redeploys for the whole startup window — and
			// forever for an agent whose pods never become ready.
			status := determineDeploymentStatus(binding, runtimeReplicaState{})
			return status == DeploymentStatusInProgress, nil
		}
	}

	return false, nil
}

// runtimeReplicaState is the agent's live pod readiness, read from the SandboxWarmPool
// in the release binding's Kubernetes resource tree.
//
// A ReleaseBinding reports Ready=True (and ResourcesReady=True, "All N resources ready")
// as soon as the dataplane resources are applied — it never observes whether a pod passed
// its readiness probe. An agent whose container is still booting therefore shows as Ready
// on the binding while its Service has zero ready endpoints, which is what made the console
// report "active" while invocations still failed with 503. The warm pool's replica counts
// are the only readiness signal available, so they are consulted separately.
//
// found is false when the state could not be determined (no warm pool node in the tree, or
// the tree fetch failed); callers then fall back to the binding conditions alone rather than
// reporting a worse status than they can prove.
type runtimeReplicaState struct {
	found   bool
	desired int32
	ready   int32

	// notReadyResource describes a resource the deployment depends on that reports itself not
	// ready — in practice an ExternalSecret that will not sync, which leaves the container
	// in CreateContainerConfigError ("secret ... not found") indefinitely. It separates
	// "cannot start" from "still starting" so a broken deployment is not reported as
	// in-progress forever. Empty when nothing reported itself unready.
	notReadyResource string
}

// isBooting reports whether the agent is expected to be serving but no replica is ready
// yet, and nothing is known to be preventing it from starting.
func (r runtimeReplicaState) isBooting() bool {
	return r.found && r.desired > 0 && r.ready == 0 && r.notReadyResource == ""
}

// isFailed reports whether the agent cannot serve and a dependency explains why.
// Requires ready == 0: a pool still serving on a previously synced Secret is working,
// whatever that Secret's ExternalSecret currently reports.
func (r runtimeReplicaState) isFailed() bool {
	return r.found && r.desired > 0 && r.ready == 0 && r.notReadyResource != ""
}

// runtimeReplicaStateFromTree extracts warm pool replica counts and any blocking
// dependency failure from a resource tree.
//
// Node objects are inspected rather than the nodes' health field, which cannot be used
// for either signal: OpenChoreo reports the SandboxWarmPool as Healthy regardless of how
// many replicas are ready, and reports an ExternalSecret as Healthy while its own status
// says Ready=False/SecretSyncedError. Pods are not in the tree at all (and the OpenChoreo
// API exposes no pod endpoint), so container-level failures such as ImagePullBackOff or
// CrashLoopBackOff cannot be detected here.
func runtimeReplicaStateFromTree(tree *gen.K8sResourceTreeResponse) runtimeReplicaState {
	if tree == nil {
		return runtimeReplicaState{}
	}

	state := runtimeReplicaState{}
	for _, rendered := range tree.RenderedReleases {
		for i := range rendered.Nodes {
			node := &rendered.Nodes[i]

			if node.Kind == resourceKindSandboxWarmPool {
				state.found = true
				// A pool with no status yet has nothing ready; the zero counts already say so.
				if status, ok := node.Object["status"].(map[string]interface{}); ok {
					state.desired = replicaCount(status, "replicas")
					state.ready = replicaCount(status, "readyReplicas")
				}
			}

			// Any resource that reports itself not ready is a candidate explanation. No kind
			// is singled out: ExternalSecret happens to be the only kind in the tree today
			// that publishes a Ready condition (Backend and RestApi use Accepted/Programmed,
			// the rest publish none), so naming it would add a rule without changing what is
			// matched, and would need editing whenever another kind starts reporting Ready.
			if state.notReadyResource == "" {
				state.notReadyResource = notReadyCondition(node)
			}
		}
	}

	return state
}

// notReadyCondition returns a description of a node's Ready=False condition, or "" when
// the node is ready or reports no Ready condition.
func notReadyCondition(node *gen.ResourceNode) string {
	status, ok := node.Object["status"].(map[string]interface{})
	if !ok {
		return ""
	}
	conditions, ok := status["conditions"].([]interface{})
	if !ok {
		return ""
	}

	for _, raw := range conditions {
		condition, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if condition["type"] != "Ready" || condition["status"] != "False" {
			continue
		}

		reason, _ := condition["reason"].(string)
		message, _ := condition["message"].(string)
		return strings.TrimSpace(fmt.Sprintf("%s %s: %s %s", node.Kind, node.Name, reason, message))
	}

	return ""
}

// replicaCount reads an integral replica field out of an unstructured status map. JSON
// numbers decode as float64, so the concrete numeric types are handled explicitly.
func replicaCount(status map[string]interface{}, key string) int32 {
	switch v := status[key].(type) {
	case float64:
		return int32(v)
	case int64:
		return int32(v)
	case int:
		return int32(v)
	default:
		return 0
	}
}

// fetchRuntimeReplicaState looks up the live warm pool replica counts for a release binding.
// It is best effort: any failure yields an unknown state so deployment listings degrade to
// binding-only status instead of erroring.
func (c *openChoreoClient) fetchRuntimeReplicaState(ctx context.Context, namespaceName, bindingName string) runtimeReplicaState {
	if bindingName == "" {
		return runtimeReplicaState{}
	}

	resp, err := c.ocClient.GetReleaseBindingK8sResourceTreeWithResponse(ctx, namespaceName, bindingName)
	if err != nil {
		slog.Warn("failed to fetch resource tree for deployment readiness",
			"binding", bindingName, "namespace", namespaceName, "error", err)
		return runtimeReplicaState{}
	}
	if resp.StatusCode() != http.StatusOK {
		slog.Warn("resource tree request returned non-OK for deployment readiness",
			"binding", bindingName, "namespace", namespaceName, "status", resp.StatusCode())
		return runtimeReplicaState{}
	}

	state := runtimeReplicaStateFromTree(resp.JSON200)
	slog.Debug("resolved agent runtime state",
		"binding", bindingName, "namespace", namespaceName,
		"desired", state.desired, "ready", state.ready, "cause", state.notReadyResource)

	return state
}

// agentStartupBudget is the least time an agent may report "still starting" before the
// deployment is called failed instead. bootBudget raises it for an agent whose startup
// check allows longer.
//
// The number comes from the default startup probe the agent-api component type renders
// (see component-types/agent-api.yaml): initialDelaySeconds 10 + periodSeconds 5 x
// failureThreshold 60 = 310s, after which kubelet kills the container and the warm pool
// replaces the pod, plus slack for what happens before the container starts (see
// agentPreStartMargin). It is the floor for a short or switched-off startup check.
//
// Past this point the startup probe has already given up at least once, so nothing is
// still starting. Observed case: an agent throttled at its 100m CPU limit never finished
// importing, never bound its port, and cycled pods every ~5 minutes while the console
// showed "in progress" indefinitely.
const agentStartupBudget = 10 * time.Minute

// agentPreStartMargin covers what happens before the container starts at all — scheduling
// the pod, pulling the agent image and running the instrumentation init container. It is
// charged to the same clock as the startup probe, because the only timestamp available is
// the binding's (deployAttemptTime), not the container's.
const agentPreStartMargin = 5 * time.Minute

// bootBudget returns how long this binding's agent may report "still starting" before the
// deployment is called failed: the longest it may take to become ready, plus
// agentPreStartMargin, and never less than agentStartupBudget. That longest is the longer of
// its startup probe's window and its first readiness check; with the startup check off,
// also its liveness probe's window.
//
// Example: a startup check of initial delay 10s + interval 10s x 120 failures allowed has a
// window of 1210s, so the budget is 1210s + 5m = about 25 minutes. With the default checks
// (startup 310s) the budget is 10m10s; shorter or switched-off checks get the 10-minute floor.
func bootBudget(binding *gen.ReleaseBinding) time.Duration {
	healthChecks := bindingHealthChecks(binding)
	longest := max(startupProbeWindow(healthChecks.Startup), firstReadinessCheck(healthChecks.Readiness))

	// With the startup check on, liveness waits until it passes, so liveness cannot let the
	// agent start for longer. With it off, liveness runs from container start, and the agent
	// may keep starting until liveness gives up: the console tells users to give liveness an
	// initial delay longer than the agent takes to start.
	startupOff := healthChecks.Startup != nil && !utils.BoolPointerAsBool(healthChecks.Startup.Enabled, true)
	if startupOff {
		longest = max(longest, livenessProbeWindow(healthChecks.Liveness))
	}

	budget := longest + agentPreStartMargin
	if budget < agentStartupBudget {
		return agentStartupBudget
	}
	return budget
}

// bindingHealthChecks returns the health checks written onto the binding together with its
// release; agent-api.yaml renders the agent's probes from them. None written, or a value
// that can't be read, gives empty checks, which stand for the default probes.
func bindingHealthChecks(binding *gen.ReleaseBinding) models.HealthChecks {
	if binding.Spec == nil || binding.Spec.ComponentTypeEnvironmentConfigs == nil {
		return models.HealthChecks{}
	}
	healthChecks, err := healthChecksFromMap(*binding.Spec.ComponentTypeEnvironmentConfigs)
	if err != nil {
		slog.Debug("failed to read the health checks, using the default boot budget",
			"binding", binding.Metadata.Name, "error", err)
		return models.HealthChecks{}
	}
	if healthChecks == nil {
		return models.HealthChecks{}
	}
	return *healthChecks
}

// startupProbeWindow returns how long kubelet gives the agent's startup probe before it
// restarts the container (see restartWindow). Returns 0 when the startup check is switched
// off, as there is no probe to wait for.
func startupProbeWindow(startup *models.HealthCheck) time.Duration {
	// Not set: the default probe. Set: each field that is not set falls back to its default.
	if startup == nil {
		startup = &models.HealthCheck{}
	}

	// Switched off: no startup probe renders.
	if !utils.BoolPointerAsBool(startup.Enabled, true) {
		return 0
	}

	return restartWindow(startup, utils.StartupCheckDefaults)
}

// livenessProbeWindow returns how long kubelet gives the agent's liveness probe, from
// container start, before it restarts the container (see restartWindow). Returns 0 when
// there is no liveness probe: none is rendered unless the check is set and not switched off.
func livenessProbeWindow(liveness *models.HealthCheck) time.Duration {
	// Not set, or switched off: no liveness probe renders.
	if liveness == nil || !utils.BoolPointerAsBool(liveness.Enabled, true) {
		return 0
	}

	return restartWindow(liveness, utils.LivenessCheckDefaults)
}

// restartWindow returns how long a probe that keeps failing takes before kubelet restarts the
// container: initial delay + the longer of interval and timeout x failures allowed. A probe
// still running when the next is due delays it, so the longer of the two is the real gap
// between attempts. A field that is not set falls back to its default.
func restartWindow(check *models.HealthCheck, defaults utils.HealthCheckDefaults) time.Duration {
	initialDelay := int64(utils.IntPointerAsInt(check.InitialDelaySeconds, defaults.InitialDelaySeconds))
	period := int64(utils.IntPointerAsInt(check.PeriodSeconds, defaults.PeriodSeconds))
	timeout := int64(utils.IntPointerAsInt(check.TimeoutSeconds, defaults.TimeoutSeconds))
	failures := int64(utils.IntPointerAsInt(check.FailureThreshold, defaults.FailureThreshold))
	seconds := initialDelay + max(period, timeout)*failures

	// Agent Manager validates health checks before saving them, but the binding can also be
	// edited in OpenChoreo directly, whose schema sets only minimums. Keep the window between
	// 0 and the most time.Duration can hold with agentPreStartMargin still added, so a huge
	// window does not wrap around to a short or negative one.
	maxSeconds := int64((math.MaxInt64 - agentPreStartMargin) / time.Second)
	seconds = min(max(seconds, 0), maxSeconds)
	return time.Duration(seconds) * time.Second
}

// firstReadinessCheck returns the latest the agent's first readiness check can run: its
// initial delay + one interval. Kubelet runs no readiness check before the initial delay,
// counted from container start whether or not a startup check is on, and the first one can
// land up to an interval after it. An agent that loads a model behind a long readiness delay
// cannot be ready sooner. Returns 0 when the readiness check is switched off: the agent is
// ready as soon as it is running.
func firstReadinessCheck(readiness *models.HealthCheck) time.Duration {
	// Not set: the default probe. Set: each field that is not set falls back to its default.
	if readiness == nil {
		readiness = &models.HealthCheck{}
	}

	// Switched off: no readiness probe renders.
	if !utils.BoolPointerAsBool(readiness.Enabled, true) {
		return 0
	}

	// Each is an int32, so the sum fits in time.Duration; only a negative value from a direct
	// edit in OpenChoreo needs guarding.
	defaults := utils.ReadinessCheckDefaults
	initialDelay := int64(utils.IntPointerAsInt(readiness.InitialDelaySeconds, defaults.InitialDelaySeconds))
	period := int64(utils.IntPointerAsInt(readiness.PeriodSeconds, defaults.PeriodSeconds))
	seconds := max(initialDelay+period, 0)
	return time.Duration(seconds) * time.Second
}

// bootDeadlineExceeded reports whether a booting agent has been booting for longer than
// its pod could plausibly take to start (bootBudget).
//
// Measured from deployAttemptTime, never from getLastDeployedTime: the latter falls back
// to the binding's creation timestamp, which would date a rollout that has just started
// to whenever the binding first appeared and fail it on the spot.
//
// A binding whose status records no deploy returns false: without a clock this cannot
// prove the agent is failed, and reporting a healthy-but-slow rollout as failed is the
// worse error.
func bootDeadlineExceeded(binding *gen.ReleaseBinding) bool {
	started := deployAttemptTime(binding)
	if started.IsZero() {
		return false
	}
	return time.Since(started) > bootBudget(binding)
}

// probedPorts lists the ports the platform's TCP startup probe targets, taken from the
// endpoints the binding publishes. Logged when a boot overruns its budget: the platform
// cannot see inside the pod, so the port it probes is the one fact that lets an operator
// tell a wrongly-declared port (or an agent bound to 127.0.0.1) from an agent that is
// merely too slow. Empty when the binding publishes no service URL.
func probedPorts(binding *gen.ReleaseBinding) []int32 {
	if binding.Status == nil || binding.Status.Endpoints == nil {
		return nil
	}
	var ports []int32
	for _, ep := range *binding.Status.Endpoints {
		if ep.ServiceURL != nil && ep.ServiceURL.Port != nil {
			ports = append(ports, *ep.ServiceURL.Port)
		}
	}
	return ports
}

// bindingEnvironment is a nil-safe read of the binding's environment for logging.
func bindingEnvironment(binding *gen.ReleaseBinding) string {
	if binding.Spec == nil {
		return ""
	}
	return binding.Spec.Environment
}

// determineDeploymentStatus determines deployment status from release binding conditions,
// downgrading "active" to "in-progress" while the agent's pods are still starting.
// Pass an unknown runtimeReplicaState to derive the status from the binding alone.
func determineDeploymentStatus(binding *gen.ReleaseBinding, runtime runtimeReplicaState) string {
	if binding == nil {
		return DeploymentStatusNotDeployed
	}

	// Check if the binding state is set to Undeploy (suspended)
	if binding.Spec != nil && binding.Spec.State != nil && *binding.Spec.State == gen.ReleaseBindingSpecStateUndeploy {
		return DeploymentStatusSuspended
	}

	if binding.Status == nil || binding.Status.Conditions == nil {
		return DeploymentStatusNotDeployed
	}

	// Check conditions for status
	for _, condition := range *binding.Status.Conditions {
		// Look for "Ready" condition
		if condition.Type == "Ready" {
			switch condition.Status {
			case "True":
				// The binding is applied, but the agent cannot serve traffic until a pod
				// passes its readiness probe. Reporting "active" here is what let callers
				// invoke an agent whose container was still booting and get a 503.
				if runtime.isFailed() {
					return DeploymentStatusFailed
				}
				if runtime.isBooting() {
					// Nothing in the resource tree distinguishes "still starting" from
					// "will never start": pods are absent from it, the warm pool reports
					// Healthy at zero ready replicas, and it publishes no Ready condition
					// for notReadyResource to pick up. Elapsed time is the only signal
					// left, so a boot that overruns its budget is reported as failed
					// rather than sitting at in-progress forever.
					if bootDeadlineExceeded(binding) {
						// The response carries only a status, so this log is the sole
						// record of WHY a deployment went from starting to failed. It
						// names what was observed — nothing accepted connections on the
						// probed port in time — and not a cause: a wrong port, a bind to
						// 127.0.0.1, a crash during startup and a CPU-throttled import
						// are indistinguishable from outside the pod, so asserting one
						// would send the operator after the wrong problem.
						slog.Debug("Agent never became ready within the startup budget, reporting failed",
							"binding", binding.Metadata.Name,
							"environment", bindingEnvironment(binding),
							"elapsed", time.Since(deployAttemptTime(binding)).Round(time.Second),
							"budget", bootBudget(binding),
							"probedPorts", probedPorts(binding),
							"desiredReplicas", runtime.desired,
							"readyReplicas", runtime.ready)
						return DeploymentStatusFailed
					}
					return DeploymentStatusInProgress
				}
				return DeploymentStatusActive
			case "False":
				// Check reason for more specific status
				switch condition.Reason {
				case "Progressing", "Pending", "ResourcesProgressing":
					return DeploymentStatusInProgress
				case "Failed", "Error":
					return DeploymentStatusFailed
				}
				return DeploymentStatusFailed
			}
		}
	}

	return DeploymentStatusInProgress
}

func findPromotionTargetEnvironment(sourceEnvName string, promotionPaths []models.PromotionPath, environmentMap map[string]*models.EnvironmentResponse) *models.PromotionTargetEnvironment {
	for _, path := range promotionPaths {
		if path.SourceEnvironmentRef != sourceEnvName {
			continue
		}

		// Since promotion is linear, take the first (and only) target
		if len(path.TargetEnvironmentRefs) == 0 {
			return nil
		}

		targetEnvName := path.TargetEnvironmentRefs[0].Name
		var targetDisplayName string
		if env, exists := environmentMap[targetEnvName]; exists {
			targetDisplayName = env.DisplayName
		}
		return &models.PromotionTargetEnvironment{
			Name:        targetEnvName,
			DisplayName: targetDisplayName,
		}
	}
	return nil
}

func toDeploymentDetailsResponse(binding *gen.ReleaseBinding, componentRelease *gen.ComponentRelease, environmentMap map[string]*models.EnvironmentResponse, promotionTargetEnv *models.PromotionTargetEnvironment, workloadEndpoints map[string]*gen.WorkloadEndpoint, liveWorkloadContainerImage string, runtime runtimeReplicaState) (*models.DeploymentResponse, error) {
	if binding == nil || binding.Spec == nil {
		return nil, fmt.Errorf("release binding is nil or has no spec")
	}

	status := determineDeploymentStatus(binding, runtime)

	// Extract endpoints from release binding status, enriched with workload endpoint info
	endpoints := extractEndpointsFromBinding(binding, workloadEndpoints)

	deployedImage := findDeployedImageFromComponentRelease(componentRelease)
	if deployedImage == "" && liveWorkloadContainerImage != "" {
		deployedImage = liveWorkloadContainerImage
	}

	environment := binding.Spec.Environment
	var environmentDisplayName, environmentUUID string
	if env, exists := environmentMap[environment]; exists {
		environmentDisplayName, environmentUUID = env.DisplayName, env.UUID
	}

	t := getLastDeployedTime(binding)
	var lastDeployedAt *time.Time
	if !t.IsZero() {
		lastDeployedAt = &t
	}

	// The health checks this environment runs: those of the build it runs, written onto the
	// binding with its release. A value that can't be read is left out rather than failing the
	// whole deployment list, as when reading an agent.
	var healthChecks *models.HealthChecks
	if binding.Spec.ComponentTypeEnvironmentConfigs != nil {
		var err error
		healthChecks, err = healthChecksFromMap(*binding.Spec.ComponentTypeEnvironmentConfigs)
		if err != nil {
			slog.Warn("failed to read an environment's health checks", "binding", binding.Metadata.Name, "error", err)
		}
	}

	return &models.DeploymentResponse{
		ImageId:                    deployedImage,
		Status:                     status,
		Environment:                environment,
		EnvironmentUUID:            environmentUUID,
		EnvironmentDisplayName:     environmentDisplayName,
		PromotionTargetEnvironment: promotionTargetEnv,
		LastDeployedAt:             lastDeployedAt,
		Endpoints:                  endpoints,
		HealthChecks:               healthChecks,
	}, nil
}

// getLastDeployedTime extracts the most accurate last deployed time from a ReleaseBinding.
// Sandbox agents stay Ready=True across redeploys — only LastSpecUpdateTime changes on each
// deploy — so we take the max of both to return the true last-deployed time.
func getLastDeployedTime(binding *gen.ReleaseBinding) time.Time {
	if t := deployAttemptTime(binding); !t.IsZero() {
		return t
	}
	// Nothing records a deploy: the binding has existed since creation without one
	// being observed, which is the closest answer available for display.
	if binding.Metadata.CreationTimestamp != nil {
		return *binding.Metadata.CreationTimestamp
	}

	return time.Time{}
}

// deployAttemptTime returns when the current deploy attempt was last observed, from the
// binding's status alone. Zero when the status records no deploy.
//
// Deliberately excludes Metadata.CreationTimestamp, which getLastDeployedTime falls back
// to: creation dates a binding, not an attempt to start the agent. A binding created
// weeks ago and redeployed a moment ago would otherwise measure a rollout that has just
// begun as weeks old.
func deployAttemptTime(binding *gen.ReleaseBinding) time.Time {
	var readyTime, specUpdateTime time.Time

	if binding.Status != nil {
		if binding.Status.Conditions != nil {
			for _, c := range *binding.Status.Conditions {
				if c.Type == "Ready" {
					readyTime = c.LastTransitionTime
				}
			}
		}
		if binding.Status.LastSpecUpdateTime != nil {
			specUpdateTime = *binding.Status.LastSpecUpdateTime
		}
	}

	if specUpdateTime.After(readyTime) {
		return specUpdateTime
	}
	return readyTime
}

// extractEndpointsFromBinding extracts endpoint URLs from the release binding status
// and enriches them with visibility and schema info from workload endpoints
func extractEndpointsFromBinding(binding *gen.ReleaseBinding, workloadEndpoints map[string]*gen.WorkloadEndpoint) []models.Endpoint {
	if binding == nil || binding.Status == nil || binding.Status.Endpoints == nil {
		return []models.Endpoint{}
	}

	endpoints := make([]models.Endpoint, 0, len(*binding.Status.Endpoints))
	for _, ep := range *binding.Status.Endpoints {
		var urlStr string
		// Use ExternalURLs based on IsLocalDevEnv config
		if ep.ExternalURLs != nil {
			var endpointURL *gen.EndpointURL
			if config.GetConfig().TLSConfig.EnableTLS {
				endpointURL = ep.ExternalURLs.Https
			} else {
				endpointURL = ep.ExternalURLs.Http
			}
			if endpointURL != nil {
				urlStr = buildEndpointURLString(endpointURL)
			}
		}

		endpoint := models.Endpoint{
			Name: ep.Name,
			URL:  urlStr,
		}

		// Enrich with visibility from workload endpoint
		if workloadEp, exists := workloadEndpoints[ep.Name]; exists {
			if workloadEp.Visibility != nil && len(*workloadEp.Visibility) > 0 {
				endpoint.Visibility = string((*workloadEp.Visibility)[0])
			}
		}

		endpoints = append(endpoints, endpoint)
	}
	return endpoints
}

// UpdateDeploymentState updates the state of a deployment (Active or Undeploy)
func (c *openChoreoClient) UpdateDeploymentState(ctx context.Context, ouID, projectName, componentName, environment string, state gen.ReleaseBindingSpecState) error {
	if state == gen.ReleaseBindingSpecStateActive {
		if err := workloadpolicy.Check(ctx, ouID); err != nil {
			return err
		}
	}
	namespaceName := c.NamespaceFor(ouID)
	// List release bindings for the component
	bindingsResp, err := c.ocClient.ListReleaseBindingsWithResponse(ctx, namespaceName, &gen.ListReleaseBindingsParams{
		Component: &componentName,
		Limit:     &defaultListLimit,
	})
	if err != nil {
		return fmt.Errorf("failed to list release bindings: %w", err)
	}

	if bindingsResp.StatusCode() != http.StatusOK {
		return handleErrorResponse(bindingsResp.StatusCode(), ErrorResponses{
			JSON401: bindingsResp.JSON401,
			JSON403: bindingsResp.JSON403,
			JSON404: bindingsResp.JSON404,
			JSON500: bindingsResp.JSON500,
		})
	}

	// Find the binding for the specified environment
	var targetBinding *gen.ReleaseBinding
	if bindingsResp.JSON200 != nil {
		for i := range bindingsResp.JSON200.Items {
			binding := &bindingsResp.JSON200.Items[i]
			if binding.Spec != nil && binding.Spec.Environment == environment {
				targetBinding = binding
				break
			}
		}
	}

	if targetBinding == nil {
		return fmt.Errorf("no release binding found for environment %s: %w", environment, utils.ErrNotFound)
	}

	if state == gen.ReleaseBindingSpecStateActive && targetBinding.Metadata.Annotations != nil && (*targetBinding.Metadata.Annotations)["cloud.wso2.com/lifecycle-suspended-at"] != "" {
		return workloadpolicy.ErrSuspended
	}
	// An explicit stop supersedes the lifecycle restore intent.
	if state == gen.ReleaseBindingSpecStateUndeploy && targetBinding.Metadata.Annotations != nil {
		delete(*targetBinding.Metadata.Annotations, "cloud.wso2.com/lifecycle-suspended-at")
	}
	// Update the state
	targetBinding.Spec.State = &state

	// Update the release binding
	bindingName := targetBinding.Metadata.Name
	targetBinding.Metadata.Labels = c.withResourceLabels(targetBinding.Metadata.Labels)
	updateResp, err := c.ocClient.UpdateReleaseBindingWithResponse(ctx, namespaceName, bindingName, *targetBinding)
	if err != nil {
		return fmt.Errorf("failed to update release binding: %w", err)
	}

	if updateResp.StatusCode() != http.StatusOK {
		return handleErrorResponse(updateResp.StatusCode(), ErrorResponses{
			JSON401: updateResp.JSON401,
			JSON403: updateResp.JSON403,
			JSON404: updateResp.JSON404,
			JSON500: updateResp.JSON500,
		})
	}

	return nil
}

// extractImageFromWorkloadMap reads container image from OpenChoreo workload JSON shapes.
func extractImageFromWorkloadMap(workload map[string]interface{}) string {
	if len(workload) == 0 {
		return ""
	}
	if img, ok, err := unstructured.NestedString(workload, "spec", "container", "image"); err == nil && ok && img != "" {
		return img
	}
	if img, ok, err := unstructured.NestedString(workload, "container", "image"); err == nil && ok && img != "" {
		return img
	}
	containers, found, err := unstructured.NestedSlice(workload, "spec", "containers")
	if err == nil && found {
		for _, c := range containers {
			cm, ok := c.(map[string]interface{})
			if !ok {
				continue
			}
			if img, ok := cm["image"].(string); ok && img != "" {
				return img
			}
		}
	}
	return ""
}

// findDeployedImageFromComponentRelease extracts the deployed image from the ComponentRelease workload spec
// The image is located at spec.container.image (or equivalent) within the frozen workload object.
func findDeployedImageFromComponentRelease(release *gen.ComponentRelease) string {
	if release == nil || release.Spec == nil {
		return ""
	}

	workload := release.Spec.Workload
	if len(workload) == 0 {
		return ""
	}

	return extractImageFromWorkloadMap(workload)
}

// GetReleaseBindingServiceURL reads the workload's in-cluster address for one
// environment out of the release binding's status.
//
// The address is READ rather than derived. OpenChoreo already publishes it —
// the agent-api ComponentType renders a Service named after the component in
// the component's namespace, and the binding reports it as {Host, Port, Scheme,
// Path} — so deriving it a second time from a naming convention would duplicate
// something this repo does not own, and drift the moment OpenChoreo changed it.
// The platform already treats this field as authoritative: probedPorts aims the
// TCP startup probe with its Port.
//
// An empty string with a nil error is the normal state immediately after a
// deploy: status is populated only once the binding reconciles. Callers must
// distinguish it from an error and retry rather than publish.
//
// Selection: see bindingServiceURL. A binding with no HTTP endpoint returns "",
// the same as one that has not reconciled.
func (c *openChoreoClient) GetReleaseBindingServiceURL(ctx context.Context, ouID, componentName, environment string) (string, error) {
	binding, err := c.findReleaseBindingForEnv(ctx, c.NamespaceFor(ouID), componentName, environment)
	if err != nil {
		return "", fmt.Errorf("failed to find release binding for %s: %w", componentName, err)
	}
	return bindingServiceURL(binding, componentName), nil
}

// ErrReleaseBindingNotFound means the component has no release binding in the environment.
// It also matches utils.ErrNotFound.
var ErrReleaseBindingNotFound = fmt.Errorf("release binding: %w", utils.ErrNotFound)

// ErrEndpointNotFound means the binding has no endpoint with the requested name.
var ErrEndpointNotFound = errors.New("endpoint not found on release binding")

// ErrAmbiguousReleaseBinding means the component has more than one release binding in the environment, one per
// deployment track for example, and no binding name was given to pick one.
var ErrAmbiguousReleaseBinding = errors.New("more than one release binding")

// ErrReleaseBindingMismatch means the named release binding is for another project or environment.
var ErrReleaseBindingMismatch = errors.New("release binding is for another project or environment")

// GetReleaseBindingEndpointServiceURL returns the in-cluster service URL of the named endpoint
// of a component's release binding in an environment, scoped to the project so a same-named
// component in another project is never picked. releaseBindingName picks the binding when the
// component has more than one in the environment; empty, the environment's only binding is used.
// It returns "" with a nil error while the binding exists but has not reconciled the endpoint's
// URL yet, ErrReleaseBindingNotFound when there is no such binding, ErrAmbiguousReleaseBinding
// when no name is given and there is more than one, ErrReleaseBindingMismatch when the named
// binding is for another project or environment, and ErrEndpointNotFound when the binding has
// reconciled endpoints and none is named endpointName.
func (c *openChoreoClient) GetReleaseBindingEndpointServiceURL(
	ctx context.Context, ouID, projectName, componentName, endpointName, environment, releaseBindingName string,
) (string, error) {
	items, err := c.listComponentReleaseBindings(ctx, c.NamespaceFor(ouID), componentName)
	if err != nil {
		return "", fmt.Errorf("failed to find release binding for %s: %w", componentName, err)
	}
	binding, err := selectProjectReleaseBinding(items, projectName, componentName, environment, releaseBindingName)
	if err != nil {
		return "", err
	}
	if binding.Status == nil || binding.Status.Endpoints == nil || len(*binding.Status.Endpoints) == 0 {
		return "", nil
	}
	for _, ep := range *binding.Status.Endpoints {
		if ep.Name != endpointName {
			continue
		}
		return serviceURLString(ep.ServiceURL), nil
	}
	return "", fmt.Errorf("endpoint %q on component %q: %w", endpointName, componentName, ErrEndpointNotFound)
}

// selectProjectReleaseBinding picks the component's binding in the project and environment: the one named
// bindingName, or else the only one.
func selectProjectReleaseBinding(items []gen.ReleaseBinding, projectName, componentName, env, bindingName string) (*gen.ReleaseBinding, error) {
	if bindingName != "" {
		for i, b := range items {
			if b.Metadata.Name != bindingName {
				continue
			}
			if b.Spec == nil || b.Spec.Environment != env || b.Spec.Owner.ProjectName != projectName {
				return nil, fmt.Errorf("release binding %q of component %q: %w", bindingName, componentName, ErrReleaseBindingMismatch)
			}
			return &items[i], nil
		}
		return nil, fmt.Errorf("no release binding %q for component %q: %w", bindingName, componentName, ErrReleaseBindingNotFound)
	}
	var matches []int
	for i, b := range items {
		if b.Spec != nil && b.Spec.Environment == env && b.Spec.Owner.ProjectName == projectName {
			matches = append(matches, i)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no release binding for component %q in environment %q: %w", componentName, env, ErrReleaseBindingNotFound)
	case 1:
		return &items[matches[0]], nil
	}
	names := make([]string, 0, len(matches))
	for _, i := range matches {
		names = append(names, items[i].Metadata.Name)
	}
	return nil, fmt.Errorf("component %q has %d release bindings in environment %q (%s): %w",
		componentName, len(matches), env, strings.Join(names, ", "), ErrAmbiguousReleaseBinding)
}

// ReleaseBindingRollout is the release an environment's binding points at, and whether it serves it yet.
type ReleaseBindingRollout struct {
	ServiceURL string
	// ExternalURL is the gateway URL of the same endpoint as ServiceURL, or "" before it is routed.
	ExternalURL string
	ReleaseName string
	// Serving is false until the release's workload finishes rolling out, so old pods are gone.
	Serving bool
	// Deployed is false when the environment has no binding or its binding is undeployed.
	Deployed bool
}

func (c *openChoreoClient) GetReleaseBindingRollout(ctx context.Context, ouID, componentName, environment string) (ReleaseBindingRollout, error) {
	binding, err := c.findReleaseBindingForEnv(ctx, c.NamespaceFor(ouID), componentName, environment)
	if err != nil {
		return ReleaseBindingRollout{}, fmt.Errorf("failed to find release binding for %s: %w", componentName, err)
	}
	if binding == nil {
		return ReleaseBindingRollout{}, nil
	}
	status := determineDeploymentStatus(binding, runtimeReplicaState{})
	rollout := ReleaseBindingRollout{
		ServiceURL:  bindingServiceURL(binding, componentName),
		ExternalURL: bindingExternalURL(binding, componentName),
		Serving:     status == DeploymentStatusActive,
		Deployed:    status != DeploymentStatusSuspended,
	}
	if binding.Spec != nil && binding.Spec.ReleaseName != nil {
		rollout.ReleaseName = *binding.Spec.ReleaseName
	}
	return rollout, nil
}

func (c *openChoreoClient) GetReleaseBindingTraits(ctx context.Context, ouID, componentName, environment string) ([]TraitType, bool, error) {
	namespace := c.NamespaceFor(ouID)
	binding, err := c.findReleaseBindingForEnv(ctx, namespace, componentName, environment)
	if err != nil {
		return nil, false, fmt.Errorf("failed to find release binding for %s: %w", componentName, err)
	}
	if binding == nil || binding.Spec == nil || binding.Spec.ReleaseName == nil || *binding.Spec.ReleaseName == "" {
		return nil, false, nil
	}
	releaseName := *binding.Spec.ReleaseName
	resp, err := c.ocClient.GetComponentReleaseWithResponse(ctx, namespace, releaseName)
	if err != nil {
		return nil, false, fmt.Errorf("failed to get component release %s: %w", releaseName, err)
	}
	if resp.StatusCode() != http.StatusOK {
		return nil, false, handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON404: resp.JSON404,
			JSON500: resp.JSON500,
		})
	}
	if resp.JSON200 == nil {
		return nil, false, fmt.Errorf("invalid OpenChoreo response: missing component release %q payload", releaseName)
	}
	return componentReleaseTraits(resp.JSON200), true, nil
}

// componentReleaseTraits reads the typed trait instances, not spec.traits, which holds untyped frozen trait specs.
func componentReleaseTraits(release *gen.ComponentRelease) []TraitType {
	if release.Spec == nil || release.Spec.ComponentProfile == nil || release.Spec.ComponentProfile.Traits == nil {
		return nil
	}
	traits := make([]TraitType, 0, len(*release.Spec.ComponentProfile.Traits))
	for _, trait := range *release.Spec.ComponentProfile.Traits {
		traits = append(traits, TraitType(trait.Name))
	}
	return traits
}

// ReleaseAgentAPIKeyTrait is how the env-injection trait frozen into a component release
// delivers the agent API key.
type ReleaseAgentAPIKeyTrait struct {
	// Attached is true when the release carries the env-injection trait. Agents without it
	// (buildpacks other than Python and Ballerina, kind-sourced agents) get no agent API key.
	Attached bool
	// TakesEnvVarKey is true when an empty agentApiKeySecretRef makes the trait leave the key to
	// the agent's AMP_AGENT_API_KEY env var, or when the release has no env-injection trait.
	// Releases cut before the trait learned that fetch the key from agentApiKeySecretRef whatever
	// its value, so an empty one leaves their pods referencing a Secret that is never created.
	TakesEnvVarKey bool
	// SecretRef and SecretProperty are the remote store path the release's trait instance was
	// given. Only agents created before the key moved to the env var have one.
	SecretRef      string
	SecretProperty string
}

// GetReleaseAgentAPIKeyTrait reads how the release bound in the environment delivers the agent
// API key. An environment with no bound release reports TakesEnvVarKey, as there is no frozen
// trait to contradict it.
func (c *openChoreoClient) GetReleaseAgentAPIKeyTrait(ctx context.Context, ouID, componentName, environment string) (ReleaseAgentAPIKeyTrait, error) {
	namespace := c.NamespaceFor(ouID)
	binding, err := c.findReleaseBindingForEnv(ctx, namespace, componentName, environment)
	if err != nil {
		return ReleaseAgentAPIKeyTrait{}, fmt.Errorf("failed to find release binding for %s: %w", componentName, err)
	}
	if binding == nil || binding.Spec == nil || binding.Spec.ReleaseName == nil || *binding.Spec.ReleaseName == "" {
		return ReleaseAgentAPIKeyTrait{TakesEnvVarKey: true}, nil
	}
	releaseName := *binding.Spec.ReleaseName
	resp, err := c.ocClient.GetComponentReleaseWithResponse(ctx, namespace, releaseName)
	if err != nil {
		return ReleaseAgentAPIKeyTrait{}, fmt.Errorf("failed to get component release %s: %w", releaseName, err)
	}
	if resp.StatusCode() != http.StatusOK {
		return ReleaseAgentAPIKeyTrait{}, handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON404: resp.JSON404,
			JSON500: resp.JSON500,
		})
	}
	if resp.JSON200 == nil {
		return ReleaseAgentAPIKeyTrait{}, fmt.Errorf("invalid OpenChoreo response: missing component release %q payload", releaseName)
	}
	return releaseAgentAPIKeyTrait(resp.JSON200), nil
}

// GetReleaseBindingAgentAPIKeySecretRef returns the env-injection trait's per-environment
// agentApiKeySecretRef on the component's release binding in the environment, or "" when the
// binding or the setting does not exist.
func (c *openChoreoClient) GetReleaseBindingAgentAPIKeySecretRef(ctx context.Context, ouID, componentName, environment string) (string, error) {
	binding, err := c.findReleaseBindingForEnv(ctx, c.NamespaceFor(ouID), componentName, environment)
	if err != nil {
		return "", fmt.Errorf("failed to find release binding for %s: %w", componentName, err)
	}
	return bindingAgentAPIKeySecretRef(binding, componentName), nil
}

// bindingAgentAPIKeySecretRef reads the env-injection trait's agentApiKeySecretRef from a
// release binding's per-environment trait configs.
func bindingAgentAPIKeySecretRef(binding *gen.ReleaseBinding, componentName string) string {
	if binding == nil || binding.Spec == nil || binding.Spec.TraitEnvironmentConfigs == nil {
		return ""
	}
	cfg, _ := (*binding.Spec.TraitEnvironmentConfigs)[componentName+"-"+string(TraitEnvInjection)].(map[string]interface{})
	ref, _ := cfg["agentApiKeySecretRef"].(string)
	return ref
}

// releaseAgentAPIKeyTrait reads the env-injection trait frozen into release. The trait leaves
// the key to the env var when its ExternalSecret is gated by includeWhen.
func releaseAgentAPIKeyTrait(release *gen.ComponentRelease) ReleaseAgentAPIKeyTrait {
	result := ReleaseAgentAPIKeyTrait{TakesEnvVarKey: true}
	if release.Spec == nil {
		return result
	}
	if release.Spec.Traits != nil {
		for _, trait := range *release.Spec.Traits {
			if name, _ := trait["name"].(string); name != string(TraitEnvInjection) {
				continue
			}
			result.Attached = true
			spec, _ := trait["spec"].(map[string]interface{})
			creates, _ := spec["creates"].([]interface{})
			for _, item := range creates {
				create, _ := item.(map[string]interface{})
				template, _ := create["template"].(map[string]interface{})
				if kind, _ := template["kind"].(string); kind != "ExternalSecret" {
					continue
				}
				if includeWhen, _ := create["includeWhen"].(string); includeWhen == "" {
					result.TakesEnvVarKey = false
				}
			}
		}
	}
	if profile := release.Spec.ComponentProfile; profile != nil && profile.Traits != nil {
		for _, trait := range *profile.Traits {
			if trait.Name != string(TraitEnvInjection) || trait.Parameters == nil {
				continue
			}
			result.SecretRef, _ = (*trait.Parameters)["agentApiKeySecretRef"].(string)
			result.SecretProperty, _ = (*trait.Parameters)["agentApiKeySecretProperty"].(string)
		}
	}
	return result
}

// bindingExternalURL is the gateway URL of the agent's HTTP endpoint (see agentHTTPEndpoint), taking
// the https URL when TLS is enabled, as GetComponentEndpoints does. "" before the endpoint is routed.
func bindingExternalURL(binding *gen.ReleaseBinding, componentName string) string {
	ep := agentHTTPEndpoint(binding, componentName)
	if ep == nil || ep.ExternalURLs == nil {
		return ""
	}
	u := ep.ExternalURLs.Http
	if config.GetConfig().TLSConfig.EnableTLS {
		u = ep.ExternalURLs.Https
	}
	if u == nil {
		return ""
	}
	return buildEndpointURLString(u)
}

// AgentEndpointName is the name an agent component's own endpoint carries in its workload.
func AgentEndpointName(componentName string) string {
	return componentName + "-endpoint"
}

// bindingServiceURL is the in-cluster URL of the agent's HTTP endpoint (see agentHTTPEndpoint), or ""
// when the binding has none yet.
func bindingServiceURL(binding *gen.ReleaseBinding, componentName string) string {
	ep := agentHTTPEndpoint(binding, componentName)
	if ep == nil {
		return ""
	}
	return serviceURLString(ep.ServiceURL)
}

// agentHTTPEndpoint is the endpoint the agent serves HTTP on: the one named
// AgentEndpointName(componentName) when it serves HTTP, otherwise the HTTP endpoint whose name sorts
// first. The binding lists endpoints in no fixed order, so the fallback goes by name to stay the same
// across reconciles. nil when no endpoint serves HTTP with an in-cluster address.
func agentHTTPEndpoint(binding *gen.ReleaseBinding, componentName string) *gen.EndpointURLStatus {
	if binding == nil || binding.Status == nil || binding.Status.Endpoints == nil {
		return nil
	}
	own := AgentEndpointName(componentName)
	var picked *gen.EndpointURLStatus
	for i := range *binding.Status.Endpoints {
		ep := &(*binding.Status.Endpoints)[i]
		if !servesHTTP(ep) {
			continue
		}
		if ep.Name == own {
			return ep
		}
		if picked == nil || ep.Name < picked.Name {
			picked = ep
		}
	}
	return picked
}

// servesHTTP reports whether an endpoint has an in-cluster address that takes HTTP: its declared type,
// when the status carries one, is HTTP or GraphQL, and its service URL's scheme is http or https.
func servesHTTP(ep *gen.EndpointURLStatus) bool {
	if ep.Type != nil && *ep.Type != "" &&
		!strings.EqualFold(string(*ep.Type), string(gen.EndpointURLStatusTypeHTTP)) &&
		!strings.EqualFold(string(*ep.Type), string(gen.EndpointURLStatusTypeGraphQL)) {
		return false
	}
	if serviceURLString(ep.ServiceURL) == "" {
		return false
	}
	scheme := serviceURLScheme(ep.ServiceURL)
	return scheme == "http" || scheme == "https"
}

// serviceURLString renders an endpoint's in-cluster URL with its scheme lowercased, taking http when
// the scheme is absent. "" when there is no host.
func serviceURLString(serviceURL *gen.EndpointURL) string {
	if serviceURL == nil || strings.TrimSpace(serviceURL.Host) == "" {
		return ""
	}
	svc := *serviceURL
	scheme := serviceURLScheme(serviceURL)
	svc.Scheme = &scheme
	return buildEndpointURLString(&svc)
}

// serviceURLScheme is the URL's scheme, lowercased, or http when it has none.
func serviceURLScheme(serviceURL *gen.EndpointURL) string {
	if serviceURL.Scheme == nil || strings.TrimSpace(*serviceURL.Scheme) == "" {
		return "http"
	}
	return strings.ToLower(strings.TrimSpace(*serviceURL.Scheme))
}
