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
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"gorm.io/gorm"
)

var eventNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// ValidEventName reports whether name is a well-formed event type: dot
// separated lower-case words, the first of them a module or core namespace.
func ValidEventName(name string) bool {
	return eventNamePattern.MatchString(strings.ReplaceAll(name, "-", "_"))
}

// Topic is an event type that a capability contract carries, with the Go type
// of its payload. A contract package declares one, such as
// `var SubscriptionChanged = modkit.ContractTopic[SubscriptionChange]("ai-hub.subscription_changed")`;
// the module that raises it declares and publishes that value, and the modules
// that handle it subscribe to it, so the name is written once.
type Topic[T any] struct{ name string }

// Name is the topic's event type.
func (t Topic[T]) Name() string { return t.name }

var (
	contractMu     sync.RWMutex
	contractTopics = map[string]bool{}
)

// ContractTopic declares an event type that a capability contract carries. A
// module may subscribe to it whether or not the module that raises it is
// compiled in. Only packages under modkit/contracts call it, when they load;
// a malformed name panics there.
func ContractTopic[T any](name string) Topic[T] {
	if !ValidEventName(name) {
		panic(fmt.Sprintf("modkit: contract topic %q is not a valid event name", name))
	}
	contractMu.Lock()
	defer contractMu.Unlock()
	contractTopics[name] = true
	return Topic[T]{name: name}
}

// IsContractTopic reports whether a capability contract declares an event type.
func IsContractTopic(name string) bool {
	contractMu.RLock()
	defer contractMu.RUnlock()
	return contractTopics[name]
}

// ContractTopics lists the event types capability contracts declare, sorted.
func ContractTopics() []string {
	contractMu.RLock()
	defer contractMu.RUnlock()
	out := make([]string, 0, len(contractTopics))
	for name := range contractTopics {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// PublishTx records the topic's event inside tx, as Runtime.PublishTx does.
func PublishTx[T any](rt Runtime, ctx context.Context, tx *gorm.DB, t Topic[T], data T) error {
	return rt.PublishTx(ctx, tx, t.name, data)
}

// On subscribes h to the topic, as Runtime.Subscribe does, and decodes each
// event's payload into T for it.
func On[T any](rt Runtime, t Topic[T], h func(ctx context.Context, e Event, data T) error) {
	rt.Subscribe(t.name, func(ctx context.Context, e Event) error {
		var data T
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return fmt.Errorf("decoding %s: %w", e.Type, err)
		}
		return h(ctx, e, data)
	})
}
