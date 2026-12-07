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
	"crypto/rand"
	"encoding/hex"
)

// maxBudgetKeyName is how much of a budget's name a generated key keeps: with the dash and
// 8 hex characters it fills the 64 characters a gateway accepts in a budget key.
const maxBudgetKeyName = 55

// newBudgetKey makes the key a budget's spend is counted under on gateways: its name cut to
// 55 characters, a dash and 8 random lowercase hex characters.
func newBudgetKey(name string) string {
	if len(name) > maxBudgetKeyName {
		name = name[:maxBudgetKeyName]
	}
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix) // never fails: Go stops the program instead
	return name + "-" + hex.EncodeToString(suffix)
}
