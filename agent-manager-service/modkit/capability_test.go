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

package modkit

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// capRuntime is a Runtime whose capability registry is a map.
type capRuntime struct {
	Runtime
	caps map[string]any
}

func (r *capRuntime) Provide(id string, impl any)      { r.caps[id] = impl }
func (r *capRuntime) Capability(id string) (any, bool) { v, ok := r.caps[id]; return v, ok }

type greeter interface{ Greet() string }

type hello struct{}

func (hello) Greet() string { return "hello" }

var greeterCap = Cap[greeter]("test.greeter/v1")

func TestCapProvideLookup(t *testing.T) {
	rt := &capRuntime{caps: map[string]any{}}
	Provide(rt, greeterCap, greeter(hello{}))
	g, ok := Lookup(rt, greeterCap)
	assert.True(t, ok)
	assert.Equal(t, "hello", g.Greet())
	assert.Equal(t, "test.greeter/v1", greeterCap.ID())
}

func TestLookupMissingCapability(t *testing.T) {
	rt := &capRuntime{caps: map[string]any{}}
	g, ok := Lookup(rt, greeterCap)
	assert.False(t, ok)
	assert.Nil(t, g)
}

func TestContractEvent(t *testing.T) {
	name := ContractEvent("test-contract.thing_changed")
	assert.Equal(t, "test-contract.thing_changed", name)
	assert.True(t, IsContractEvent(name))
	assert.False(t, IsContractEvent("test-contract.other"))
}
