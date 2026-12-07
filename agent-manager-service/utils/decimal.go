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

package utils

import (
	"math/big"
	"strings"
)

// DecimalGreater reports whether decimal a is greater than decimal b, as money is stored (a
// decimal string such as "80.14"). An unreadable value counts as 0.
func DecimalGreater(a, b string) bool {
	return parseDecimal(a).Cmp(parseDecimal(b)) > 0
}

func parseDecimal(s string) *big.Rat {
	if r, ok := new(big.Rat).SetString(s); ok {
		return r
	}
	return new(big.Rat)
}

// USDString formats an exact amount of US dollars as the API returns money: "0" when it is zero
// (also an amount below the sixth decimal), else a decimal string exact to six decimals, trailing
// zeros dropped, with at least two decimals ("312.40", "0.025").
func USDString(r *big.Rat) string {
	s := strings.TrimRight(r.FloatString(6), "0")
	whole, frac, _ := strings.Cut(s, ".")
	if frac == "" && strings.Trim(whole, "-0") == "" {
		return "0"
	}
	for len(frac) < 2 {
		frac += "0"
	}
	return whole + "." + frac
}

// CanonicalDecimal formats an exact non-negative amount as a gateway reports it and the control
// plane stores it: no sign, no padding, no trailing zeros and no bare point, at most 12 decimals
// ("0", "1", "0.000001", "12.5"). A value with more decimals is rounded to 12.
func CanonicalDecimal(r *big.Rat) string {
	s := r.FloatString(12)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}
