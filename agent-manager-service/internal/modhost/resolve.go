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
	"slices"
	"sort"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// ResolveError is a user-facing error about the module set: a module that is
// not compiled in, or off.
type ResolveError struct {
	Msg  string `json:"error"`
	Hint string `json:"hint,omitempty"`
}

func (e *ResolveError) Error() string {
	if e.Hint != "" {
		return e.Msg + " (" + e.Hint + ")"
	}
	return e.Msg
}

// IsResolveError reports whether err is a user-facing module-set error.
func IsResolveError(err error) bool {
	var re *ResolveError
	return errors.As(err, &re)
}

func providersOf(capability string, mods map[string]modkit.Manifest) []string {
	var out []string
	for name, m := range mods {
		if slices.Contains(m.Provides, capability) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// ActivationOrder sorts active modules so the providers of the capabilities a
// module requires or optionally uses activate before it. Modules on a
// dependency cycle cannot be ordered: they are left out of the order and each
// cycle is returned as a path that ends where it starts.
func ActivationOrder(active []string, mods map[string]modkit.Manifest) ([]string, [][]string) {
	set := map[string]bool{}
	for _, a := range active {
		set[a] = true
	}
	const (
		visiting = 1
		done     = 2
	)
	color := map[string]int{}
	cyclic := map[string]bool{}
	var order []string
	var cycles [][]string
	var stack []string
	var visit func(string)
	visit = func(n string) {
		switch color[n] {
		case done:
			return
		case visiting:
			i := slices.Index(stack, n)
			cycle := append(append([]string(nil), stack[i:]...), n)
			for _, m := range cycle {
				cyclic[m] = true
			}
			cycles = append(cycles, cycle)
			return
		}
		color[n] = visiting
		stack = append(stack, n)
		deps := append(append([]string(nil), mods[n].Requires...), mods[n].Optional...)
		for _, c := range deps {
			for _, p := range providersOf(c, mods) {
				if set[p] && p != n {
					visit(p)
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[n] = done
		order = append(order, n)
	}
	sorted := append([]string(nil), active...)
	sort.Strings(sorted)
	for _, n := range sorted {
		visit(n)
	}
	out := make([]string, 0, len(order))
	for _, n := range order {
		if !cyclic[n] {
			out = append(out, n)
		}
	}
	return out, cycles
}
