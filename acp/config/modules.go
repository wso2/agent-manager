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

package config

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

// ProductModules are the modules of the full distribution, by name. A
// binary built with fewer (acp-core) reads the same config.yaml, so a listed
// module it doesn't have is skipped rather than refused; a name not here is
// a typo. A test in modules/all keeps the list equal to what it links.
var ProductModules = []string{"ai-gateway", "ai-hub", "observability", "shadow-ai-discovery"}

// ModulesOn returns the modules that are on, sorted: the modules list when
// config.yaml or ACP_MODULES declares one, else defaults (the distribution's).
// A listed product module that is not in known (the compiled-in modules) is
// skipped with a warning; any other name not in known is an error.
func ModulesOn(defaults, known []string) ([]string, error) {
	mods, err := GetModules()
	if err != nil {
		return nil, err
	}
	names := defaults
	if mods.Declared {
		names = mods.Names
	}
	listed := slices.Clone(names)
	slices.Sort(listed)
	listed = slices.Compact(listed)
	on := make([]string, 0, len(listed))
	var missing []string
	for _, n := range listed {
		switch {
		case slices.Contains(known, n):
			on = append(on, n)
		case slices.Contains(ProductModules, n):
			missing = append(missing, n)
		default:
			k := slices.Clone(known)
			slices.Sort(k)
			return nil, fmt.Errorf("unknown module %q (known: %s)", n, strings.Join(k, ", "))
		}
	}
	if len(missing) > 0 {
		slog.Warn("the modules list names modules this binary doesn't have; they stay off", "modules", missing)
	}
	return on, nil
}
