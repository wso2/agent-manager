// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package app

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGoMemoryLimit(t *testing.T) {
	env := func(vars map[string]string) func(string) string {
		return func(k string) string { return vars[k] }
	}
	cases := map[string]struct {
		vars map[string]string
		want int64
	}{
		"90% of the container's limit": {map[string]string{memoryLimitEnv: "536870912"}, 483183821},
		"surrounding space":            {map[string]string{memoryLimitEnv: " 1000\n"}, 900},
		"no container limit":           {map[string]string{}, 0},
		"GOMEMLIMIT wins":              {map[string]string{"GOMEMLIMIT": "300MiB", memoryLimitEnv: "536870912"}, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := goMemoryLimit(env(tc.vars))
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
	for _, bad := range []string{"0", "-1", "512Mi", "1.5"} {
		_, err := goMemoryLimit(env(map[string]string{memoryLimitEnv: bad}))
		assert.ErrorContains(t, err, memoryLimitEnv, bad)
	}
}
