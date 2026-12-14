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

package gwrepo

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The gateway's own rule for a budget key: 1 to 64 letters, digits, '.', '_' or '-'.
var gatewayBudgetKey = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

func TestNewBudgetKey_IsTheNameThenADashAndEightLowercaseHexCharacters(t *testing.T) {
	key := newBudgetKey("openai-monthly")
	assert.Regexp(t, `^openai-monthly-[0-9a-f]{8}$`, key)
	assert.Regexp(t, gatewayBudgetKey, key)
}

func TestNewBudgetKey_CutsALongNameSoTheKeyFitsTheGatewaysLimit(t *testing.T) {
	longest := strings.Repeat("a", 63) // the longest budget name
	key := newBudgetKey(longest)
	assert.Len(t, key, 64)
	assert.Regexp(t, `^a{55}-[0-9a-f]{8}$`, key, "the name is cut to 55 characters")
	assert.Regexp(t, gatewayBudgetKey, key)

	assert.Regexp(t, `^b{55}-[0-9a-f]{8}$`, newBudgetKey(strings.Repeat("b", 55)), "55 characters are kept whole")
	assert.Regexp(t, `^c{55}-[0-9a-f]{8}$`, newBudgetKey(strings.Repeat("c", 56)), "56 are cut to 55")
	assert.Regexp(t, `^x-[0-9a-f]{8}$`, newBudgetKey("x"), "a short name is kept whole")
}

func TestNewBudgetKey_EveryDrawIsNew(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		seen[newBudgetKey("openai-monthly")] = true
	}
	assert.Len(t, seen, 200, "the same name gets a new key each time")
}
