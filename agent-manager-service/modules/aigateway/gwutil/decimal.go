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
	"regexp"
	"strings"
)

// MaxAmountLength is the longest amount string a gateway may report.
const MaxAmountLength = 32

var canonicalAmount = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]{0,11}[1-9])?$`)

// IsCanonicalAmount reports whether s is a canonical non-negative decimal, the form
// CanonicalDecimal writes: digits without a sign, exponent, leading zeros or trailing zeros
// after the point, at most 12 decimals and 32 characters ("0", "12.5", not "12.50" or "1.0").
func IsCanonicalAmount(s string) bool {
	return len(s) <= MaxAmountLength && canonicalAmount.MatchString(s)
}

// DecimalGreater reports whether decimal a is greater than decimal b, as money is stored
// (a decimal string such as "80.14"); an unreadable value counts as 0.
func DecimalGreater(a, b string) bool {
	x, ok := new(big.Rat).SetString(a)
	if !ok {
		x = new(big.Rat)
	}
	y, ok := new(big.Rat).SetString(b)
	if !ok {
		y = new(big.Rat)
	}
	return x.Cmp(y) > 0
}

// CanonicalDecimal formats an exact non-negative amount as a gateway reports it: no sign, no
// padding, no trailing zeros and no bare point, at most 12 decimals ("0", "12.5"). A value with
// more decimals is rounded to 12.
func CanonicalDecimal(r *big.Rat) string {
	s := r.FloatString(12)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}
