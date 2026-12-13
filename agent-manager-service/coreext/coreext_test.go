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

package coreext

import (
	"context"
	"testing"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

type countingHost struct{ begun int }

type op struct{ id int }

func (h *countingHost) Capability(string) (any, bool) { return nil, false }

func (h *countingHost) Begin(context.Context, string) Operation {
	h.begun++
	return &op{id: h.begun}
}

func (*op) Run(context.Context, *gorm.DB, modkit.Phase, modkit.HookRequest) error { return nil }
func (*op) Emit(context.Context, *gorm.DB, modkit.Event) error                    { return nil }

// A change made in steps sees one operation, and so one module set, in every
// step; another resource still gets its own.
func TestStartCarriesOneOperation(t *testing.T) {
	h := &countingHost{}
	Set(h)
	defer Set(nil)
	ctx := Start(context.Background(), modkit.ResourceAgent)
	first, second := Begin(ctx, modkit.ResourceAgent), Begin(ctx, modkit.ResourceAgent)
	if first != second || h.begun != 1 {
		t.Fatalf("Begin after Start began %d operations", h.begun)
	}
	if Begin(ctx, modkit.ResourceEnvironment) == first {
		t.Fatal("an operation on another resource reused the agent's")
	}
}

type llmProxy interface{ Proxy() string }

type proxyImpl struct{}

func (proxyImpl) Proxy() string { return "p" }

// Without a host every call is a no-op.
func TestNoHostIsANoOp(t *testing.T) {
	Set(nil)
	if _, ok := Capability("llm.proxy/v1"); ok {
		t.Fatal("a capability was found with no host installed")
	}
	op := Begin(context.Background(), modkit.ResourceAgent)
	if err := op.Run(context.Background(), nil, modkit.Validate, modkit.HookRequest{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := op.Emit(context.Background(), nil, modkit.Event{}); err != nil {
		t.Fatalf("Emit: %v", err)
	}
}

func TestStaticCapabilitiesAndLookup(t *testing.T) {
	Set(Static(map[string]any{"llm.proxy/v1": proxyImpl{}, "other/v1": 42}))
	defer Set(nil)

	p, ok := Lookup[llmProxy]("llm.proxy/v1")
	if !ok || p.Proxy() != "p" {
		t.Fatalf("Lookup = %v, %v", p, ok)
	}
	if _, ok := Lookup[llmProxy]("other/v1"); ok {
		t.Fatal("a value that does not implement the interface was returned")
	}
	if _, ok := Lookup[llmProxy]("missing/v1"); ok {
		t.Fatal("a missing capability was found")
	}
}
