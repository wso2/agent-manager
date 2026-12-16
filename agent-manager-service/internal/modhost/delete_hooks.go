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

package modhost

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// hookResources are the resources whose deletes (or, for a subscription plan, locked-field updates) run
// modules' hooks.
var hookResources = []string{
	modkit.ResourceAgent, modkit.ResourceEnvironment, modkit.ResourceProject, modkit.ResourceLLMProviderTemplate,
	modkit.ResourceLLMProvider, modkit.ResourceMCPServer, modkit.ResourceEventDestination,
	modkit.ResourceSubscriptionPlan, modkit.ResourceModel, modkit.ResourceModelEndpoint,
}

// deleteHooks collects one module's delete hooks for modkit.Module.DeleteHooks.
type deleteHooks struct {
	h       *Host
	module  string
	entries []hookEntry
	errs    []error
}

func (d *deleteHooks) OnDelete(resource string, phase modkit.Phase, fn modkit.HookFunc) {
	switch {
	case !slices.Contains(hookResources, resource):
		d.errs = append(d.errs, fmt.Errorf("OnDelete: resource %q takes no hooks (want one of %s)", resource,
			strings.Join(hookResources, ", ")))
	case phase != modkit.Validate && phase != modkit.Finalize:
		d.errs = append(d.errs, fmt.Errorf("OnDelete %s: phase %q (want %s or %s)", resource, phase, modkit.Validate, modkit.Finalize))
	case resource == modkit.ResourceProject && phase != modkit.Finalize:
		d.errs = append(d.errs, fmt.Errorf("OnDelete: projects take only %s hooks", modkit.Finalize))
	case resource == modkit.ResourceEventDestination && phase != modkit.Validate:
		d.errs = append(d.errs, fmt.Errorf("OnDelete: notification channels take only %s hooks", modkit.Validate))
	case resource == modkit.ResourceSubscriptionPlan && phase != modkit.Validate:
		d.errs = append(d.errs, fmt.Errorf("OnDelete: subscription plans take only %s hooks", modkit.Validate))
	case fn == nil:
		d.errs = append(d.errs, fmt.Errorf("OnDelete %s/%s: nil hook", resource, phase))
	default:
		d.entries = append(d.entries, hookEntry{module: d.module, resource: resource, phase: phase, fn: fn})
	}
}

func (d *deleteHooks) DB() *gorm.DB { return d.h.db }

func (d *deleteHooks) Secrets() modkit.Secrets { return moduleSecrets{h: d.h, module: d.module} }

func (d *deleteHooks) Logger() *slog.Logger { return d.h.log.With("module", d.module) }

// registerDeleteHooks adds a compiled-in module's delete hooks to the snapshot
// being built, whether the module is on or off.
func (h *Host) registerDeleteHooks(name string, v *view) error {
	d := &deleteHooks{h: h, module: name}
	h.mods[name].DeleteHooks(d)
	if err := errors.Join(d.errs...); err != nil {
		return err
	}
	for _, e := range d.entries {
		if v.hooks[e.resource] == nil {
			v.hooks[e.resource] = map[modkit.Phase][]hookEntry{}
		}
		v.hooks[e.resource][e.phase] = append(v.hooks[e.resource][e.phase], e)
	}
	return nil
}
