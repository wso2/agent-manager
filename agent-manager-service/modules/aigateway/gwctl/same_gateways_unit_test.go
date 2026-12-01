// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC. licenses this file to you under the Apache License,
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

package gwctl

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSameGateways(t *testing.T) {
	a, b := "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b"
	require.True(t, sameGateways([]string{a, b}, []string{b, a}), "order does not matter")
	require.True(t, sameGateways([]string{a, a}, []string{a}), "a repeated id counts once")
	require.True(t, sameGateways([]string{"00000000-0000-0000-0000-00000000000A"}, []string{a}), "case does not matter")
	require.True(t, sameGateways([]string{}, nil), "empty equals not placed")
	require.False(t, sameGateways([]string{a}, []string{a, b}), "a gateway removed")
	require.False(t, sameGateways([]string{a, b}, []string{a}), "a gateway added")
	require.False(t, sameGateways([]string{b}, []string{a}), "a gateway replaced")
}
