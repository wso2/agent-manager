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

package gwutil

import (
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsCanonicalAmount(t *testing.T) {
	for _, ok := range []string{"0", "12.5", "80.14", "0.000000000001", strings.Repeat("9", MaxAmountLength)} {
		assert.True(t, IsCanonicalAmount(ok), ok)
	}
	for _, bad := range []string{"", "12.50", "1.0", "01", "-1", "1e3", "1.", ".5", "0.0000000000001", strings.Repeat("9", MaxAmountLength+1)} {
		assert.False(t, IsCanonicalAmount(bad), bad)
	}
}

func TestDecimalGreater(t *testing.T) {
	assert.True(t, DecimalGreater("80.14", "80.139"))
	assert.True(t, DecimalGreater("10", "9.99"), "compared as numbers, not as text")
	assert.False(t, DecimalGreater("9.99", "10"))
	assert.False(t, DecimalGreater("1.5", "1.50"))
	assert.True(t, DecimalGreater("0.01", "not a number"), "an unreadable value counts as 0")
	assert.False(t, DecimalGreater("not a number", "0.01"))
}

func TestCanonicalDecimal(t *testing.T) {
	for in, want := range map[string]string{
		"0":               "0",
		"12.5":            "12.5",
		"12.50":           "12.5",
		"100":             "100",
		"0.1234567890123": "0.123456789012",
		"0.0000000000004": "0",
		"2.9999999999999": "3",
	} {
		r, ok := new(big.Rat).SetString(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, CanonicalDecimal(r), in)
	}
}

func TestHasUnstorableText(t *testing.T) {
	assert.False(t, HasUnstorableText("gpt-4o-mini"))
	assert.True(t, HasUnstorableText("a\x00b"), "a NUL character")
	assert.True(t, HasUnstorableText("a\xffb"), "bytes that are not valid UTF-8")
}
