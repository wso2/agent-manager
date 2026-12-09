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

import "sync"

// Cap is a capability: a versioned id ("subscription.plans/v1") and the Go
// type its provider implements. A contract package declares one, such as
// `var ID = modkit.Cap[Source]("subscription.plans/v1")`, so a provider or a
// consumer that uses the wrong type does not compile.
type Cap[T any] string

// ID is the capability's id.
func (c Cap[T]) ID() string { return string(c) }

// Provide registers impl as the capability c, from Start.
func Provide[T any](rt Runtime, c Cap[T], impl T) { rt.Provide(c.ID(), impl) }

// Lookup resolves the capability c when it is called. ok is false when no
// module that is on provides it; a consumer then carries on without it. Look
// a capability up when it is needed, not once in Start: modules start in name
// order, so a provider may start after its consumer.
func Lookup[T any](rt Runtime, c Cap[T]) (T, bool) {
	var zero T
	impl, ok := rt.Capability(c.ID())
	if !ok {
		return zero, false
	}
	t, ok := impl.(T)
	return t, ok
}

var (
	contractMu     sync.RWMutex
	contractEvents = map[string]bool{}
)

// ContractEvent declares an event type that a capability contract carries,
// and returns its name. A module may subscribe to it whether or not the module
// that raises it is compiled in.
func ContractEvent(name string) string {
	contractMu.Lock()
	defer contractMu.Unlock()
	contractEvents[name] = true
	return name
}

// IsContractEvent reports whether a capability contract declares an event type.
func IsContractEvent(name string) bool {
	contractMu.RLock()
	defer contractMu.RUnlock()
	return contractEvents[name]
}
