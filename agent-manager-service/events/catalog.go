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

package events

import (
	"regexp"
	"slices"
	"sort"
	"sync/atomic"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// Type describes one event type subscriptions can name.
type Type struct {
	Name        string `json:"type"`
	Scope       Scope  `json:"scope"`
	Category    string `json:"category"`
	Description string `json:"description"`
	// Module is the module whose operations raise it, "" for the core's.
	Module string `json:"module,omitempty"`
	// Available is false for a module that is off: the type stays listed and
	// subscribable, and is delivered once the module is on.
	Available bool `json:"available"`
}

// Event types not tied to an API route.
const (
	// TypeDestinationTest is sent by the "test" action of a destination. It
	// is not in the catalog: subscriptions cannot name it, and AllEvents does
	// not match it.
	TypeDestinationTest = "destination.test"
)

// AllEvents, as a subscription's only event type, subscribes to every
// catalog type the subscription's scope can receive, including types added
// later.
const AllEvents = "*"

// routeEvent is the event an API operation emits on success.
type routeEvent struct {
	Type string
	// OmitData drops the response body (data: none in the spec): the
	// operation returns a credential (an API key, a token, an invite link)
	// that must never leave the platform in an event.
	OmitData bool
}

// The catalog is generated from the API spec: each type is declared once,
// with x-amp-event on the operation that raises it, or in x-amp-events when
// no operation does. An operation's event reaches the subscriptions of its
// scope; an agent event acting on an environment carries it (from the path or
// a handler annotation) and reaches the subscriptions whose environment filter
// selects it, and one with no environment, such as agent.updated, reaches
// them whatever their filter.
var (
	types       []Type
	typesByName = map[string]Type{}
	// routeEvents is keyed by method and path with the path parameters'
	// names left out ("PUT /identities/groups/{}"), as the spec and the
	// routes may name them differently.
	routeEvents = map[string]routeEvent{}
)

func init() {
	for _, e := range apiv1.EventTypes {
		t := Type{Name: e.Type, Scope: Scope(e.Scope), Category: e.Category, Description: e.Description, Module: e.Module}
		types = append(types, t)
		typesByName[t.Name] = t
		if e.Method != "" {
			routeEvents[routeKey(e.Method+" "+e.Path)] = routeEvent{Type: e.Type, OmitData: e.NoData}
		}
	}
}

var paramName = regexp.MustCompile(`\{[^}]*\}`)

func routeKey(pattern string) string { return paramName.ReplaceAllString(pattern, "{}") }

// available reports whether a module is on; nil means none is.
var available atomic.Pointer[func(module string) bool]

// SetAvailable tells the catalog which modules are on, so their types are
// marked available. The module host calls it once at boot.
func SetAvailable(on func(module string) bool) {
	if on == nil {
		available.Store(nil)
		return
	}
	available.Store(&on)
}

// withAvailability fills in whether t's module is on.
func withAvailability(t Type) Type {
	t.Available = t.Module == ""
	if p := available.Load(); !t.Available && p != nil {
		t.Available = (*p)(t.Module)
	}
	return t
}

// all is the catalog, marked with which types are available.
func all() []Type {
	out := make([]Type, len(types))
	for i, t := range types {
		out[i] = withAvailability(t)
	}
	return out
}

// Types returns the catalog for a scope, or every scope when scope is empty,
// ordered by category then name.
func Types(scope Scope) []Type {
	cat := all()
	out := make([]Type, 0, len(cat))
	for _, t := range cat {
		if scope == "" || t.Scope == scope {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Lookup returns the catalog entry for an event type.
func Lookup(name string) (Type, bool) {
	t, ok := typesByName[name]
	return withAvailability(t), ok
}

// LookupModule returns a module's event type; core types are not returned.
func LookupModule(name string) (Type, bool) {
	t, ok := Lookup(name)
	return t, ok && t.Module != ""
}

// NarrowerThan reports whether s sits below o: an agent scope is narrower than a project or org one.
func (s Scope) NarrowerThan(o Scope) bool { return s.rank() > o.rank() }

// rank orders scopes from the widest to the narrowest: an org holds
// projects, a project holds agents. An unknown scope ranks -1.
func (s Scope) rank() int {
	switch s {
	case ScopeOrg:
		return 0
	case ScopeProject:
		return 1
	case ScopeAgent:
		return 2
	default:
		return -1
	}
}

// Subscribable lists the catalog types a subscription at scope can name:
// those of its own scope and of every narrower one. An org subscription can
// name any type, a project subscription project and agent types, an agent
// subscription agent types only. Ordered like Types.
func Subscribable(scope Scope) []Type {
	if !scope.Valid() {
		return []Type{}
	}
	out := []Type{}
	for _, t := range Types("") {
		if t.Scope.rank() >= scope.rank() {
			out = append(out, t)
		}
	}
	return out
}

// CanSubscribe reports whether a subscription at scope can name the event
// type name. Types outside the catalog, such as TypeDestinationTest, never
// qualify.
func CanSubscribe(scope Scope, name string) bool {
	t, ok := Lookup(name)
	return ok && scope.Valid() && t.Scope.rank() >= scope.rank()
}

// Target is where a subscription sits: an org, a project of it, or an agent
// of a project.
type Target struct {
	Scope   Scope
	Project string
	Agent   string
}

// Reaches reports whether e can reach a subscription at t, by scope and
// location alone; the subscription's event types and environment filter are
// checked separately. An event reaches subscriptions at its own scope and the
// wider ones that hold it: an agent event reaches its agent's, project's and
// org's subscriptions. Never a narrower one, even when the event names a
// project or agent: project.deleted is an org event that names the project,
// so it does not reach the project's subscriptions.
func Reaches(t Target, e Event) bool {
	if !t.Scope.Valid() || !e.Scope.Valid() || e.Scope.rank() < t.Scope.rank() {
		return false
	}
	switch t.Scope {
	case ScopeProject:
		return e.Project != "" && e.Project == t.Project
	case ScopeAgent:
		return e.Project != "" && e.Agent != "" && e.Project == t.Project && e.Agent == t.Agent
	default:
		return true
	}
}

// Wants reports whether a subscription at scope naming eventTypes wants the
// event type name: it names it, or names only AllEvents, and its scope can
// receive it. A type named before it left the catalog, or before it moved to
// a wider scope, is ignored rather than delivered.
func Wants(scope Scope, eventTypes []string, name string) bool {
	if !CanSubscribe(scope, name) {
		return false
	}
	if len(eventTypes) == 1 && eventTypes[0] == AllEvents {
		return true
	}
	return slices.Contains(eventTypes, name)
}

// RouteEventType returns the event a route emits, if any. pattern is the
// route's "METHOD /path", relative to /api/v1.
func RouteEventType(pattern string) (name string, omitData bool, ok bool) {
	re, ok := routeEvents[routeKey(pattern)]
	return re.Type, re.OmitData, ok
}

// RoutePatterns lists every route that emits an event, with its path
// parameters unnamed ("PUT /identities/groups/{}"), for tests.
func RoutePatterns() []string {
	out := make([]string, 0, len(routeEvents))
	for p := range routeEvents {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
