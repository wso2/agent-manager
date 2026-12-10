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
	"slices"
	"strings"
)

// ModulesOn returns the modules that are on, sorted: the modules list when
// amp.yaml or AMP_MODULES declares one, else defaults (the distribution's).
// A name that is not in known (the compiled-in modules) is an error.
func ModulesOn(defaults, known []string) ([]string, error) {
	mods, err := GetModules()
	if err != nil {
		return nil, err
	}
	names := defaults
	if mods.Declared {
		names = mods.Names
	}
	on := slices.Clone(names)
	slices.Sort(on)
	on = slices.Compact(on)
	for _, n := range on {
		if !slices.Contains(known, n) {
			k := slices.Clone(known)
			slices.Sort(k)
			return nil, fmt.Errorf("unknown module %q (known: %s)", n, strings.Join(k, ", "))
		}
	}
	return on, nil
}
