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

// Package coreext is how the core's resource code reaches the active modules:
// it checks the extension blocks of a request, runs the modules' resource
// hooks inside the core transaction, and records core events for them. The
// module host installs the implementation at startup; until then, and in
// processes that run no modules, every call is a no-op.
package coreext

import (
	"context"
	"encoding/json"
	"sync/atomic"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// Extensions is implemented by the module host.
type Extensions interface {
	// Begin starts one create, update or delete of a resource. Every check,
	// hook and event of the operation sees the same set of active modules,
	// and its hooks share one deadline.
	Begin(ctx context.Context, resource string) Operation
	// Capability returns what an active module provides under a capability
	// id, such as "llm.proxy/v1".
	Capability(name string) (any, bool)
}

// Operation is one change to a core resource.
type Operation interface {
	// Check rejects extension blocks addressed to a module that is not
	// active or takes no hooks on the resource.
	Check(ext map[string]json.RawMessage) error
	// Run runs the hooks of one phase, inside tx when tx is not nil. It
	// returns the first validate or apply error, and on projects the first
	// finalize error; other finalize errors are only logged.
	Run(ctx context.Context, tx *gorm.DB, phase modkit.Phase, req modkit.HookRequest, ext map[string]json.RawMessage) error
	// Emit records a core event for the modules subscribed to it, inside tx.
	Emit(ctx context.Context, tx *gorm.DB, e modkit.Event) error
}

type holder struct{ Extensions }

var current atomic.Pointer[holder]

// Set installs the module host. nil restores the no-op.
func Set(x Extensions) {
	if x == nil {
		current.Store(nil)
		return
	}
	current.Store(&holder{x})
}

// Capability returns what an active module provides under the id, or false
// when no active module provides it (or no host is installed).
func Capability(name string) (any, bool) {
	if h := current.Load(); h != nil {
		return h.Capability(name)
	}
	return nil, false
}

// Lookup is Capability with the interface the caller expects; it is false
// when the provided value does not implement T.
func Lookup[T any](name string) (T, bool) {
	var zero T
	impl, ok := Capability(name)
	if !ok {
		return zero, false
	}
	t, ok := impl.(T)
	return t, ok
}

// Static is an Extensions with no hooks that provides the given capabilities,
// for processes that build the features themselves (tests).
func Static(caps map[string]any) Extensions { return static(caps) }

type static map[string]any

func (static) Begin(context.Context, string) Operation { return none{} }

func (s static) Capability(name string) (any, bool) {
	impl, ok := s[name]
	return impl, ok
}

// Begin starts an operation on the installed implementation, or a no-op one.
// When ctx carries an operation on the same resource (see Start), Begin
// returns that one instead.
func Begin(ctx context.Context, resource string) Operation {
	if c, ok := ctx.Value(opKey{}).(carried); ok && c.resource == resource {
		return c.op
	}
	if h := current.Load(); h != nil {
		return h.Begin(ctx, resource)
	}
	return none{}
}

type opKey struct{}

type carried struct {
	resource string
	op       Operation
}

// Start begins an operation and returns ctx carrying it, for a change made in
// steps: deleting an agent asks the modules (validate) before the core tears
// anything down, and deletes later, and both steps must see the same modules.
func Start(ctx context.Context, resource string) context.Context {
	return context.WithValue(ctx, opKey{}, carried{resource: resource, op: Begin(ctx, resource)})
}

type none struct{}

func (none) Check(ext map[string]json.RawMessage) error {
	for name := range ext {
		return modkit.Reject("extensions.%s: no module named %q is active", name, name)
	}
	return nil
}

func (none) Run(context.Context, *gorm.DB, modkit.Phase, modkit.HookRequest, map[string]json.RawMessage) error {
	return nil
}

func (none) Emit(context.Context, *gorm.DB, modkit.Event) error { return nil }

// Blocks converts a request's extensions object into raw blocks.
func Blocks(ext *map[string]map[string]any) (map[string]json.RawMessage, error) {
	if ext == nil || len(*ext) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	out := make(map[string]json.RawMessage, len(*ext))
	for name, block := range *ext {
		raw, err := json.Marshal(block)
		if err != nil {
			return nil, modkit.Reject("extensions.%s: %v", name, err)
		}
		out[name] = raw
	}
	return out, nil
}
