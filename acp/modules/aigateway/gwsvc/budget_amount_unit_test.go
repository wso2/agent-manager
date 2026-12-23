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

package gwsvc

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSameAmount(t *testing.T) {
	long := "1" + strings.Repeat("0", 1<<20)
	cases := []struct {
		a, b string
		want bool
	}{
		{"500", "500.00", true},
		{"500.5", "500.50", true},
		{"500", "500.01", false},
		// Only amounts of the budget amount format compare by value; the rest compare as text.
		{"5e2", "500", false},
		{"0500", "500", false},
		{long, "500", false},
		{long, long, true},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, sameAmount(c.a, c.b), "%.12s vs %.12s", c.a, c.b)
	}
}
