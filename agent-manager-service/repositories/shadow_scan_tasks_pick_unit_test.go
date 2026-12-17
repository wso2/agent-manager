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

package repositories

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestPickShadowScanTasks(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// cand is org's task n (1-based), created at t0 plus age minutes; its ID
	// sorts by org, then n.
	cand := func(org string, n, age int) shadowTaskCandidate {
		return shadowTaskCandidate{
			ID:   uuid.MustParse(fmt.Sprintf("00000000-0000-0000-0000-%s%011d", org, n)),
			OUID: org, CreatedAt: t0.Add(time.Duration(age) * time.Minute),
		}
	}
	id := func(c shadowTaskCandidate) uuid.UUID { return c.ID }
	limits := ShadowScanClaimLimits{Slots: 8, OrgLimit: 2, OrgBusyLimit: 1}
	tests := []struct {
		name       string
		candidates []shadowTaskCandidate
		running    map[string]int
		limits     ShadowScanClaimLimits
		want       []shadowTaskCandidate
	}{
		{
			name: "nothing to claim",
			want: nil, limits: limits, running: map[string]int{},
		},
		{
			name:       "a tie in running and age goes to the lower ID",
			candidates: []shadowTaskCandidate{cand("b", 1, 0), cand("a", 1, 0)},
			running:    map[string]int{},
			limits:     ShadowScanClaimLimits{Slots: 1, OrgLimit: 2, OrgBusyLimit: 1},
			want:       []shadowTaskCandidate{cand("a", 1, 0)},
		},
		{
			name:       "the fewest running go first, then the oldest task",
			candidates: []shadowTaskCandidate{cand("a", 1, 0), cand("b", 1, 5)},
			running:    map[string]int{"a": 1, "b": 0},
			limits:     ShadowScanClaimLimits{Slots: 2, OrgLimit: 3, OrgBusyLimit: 3},
			want:       []shadowTaskCandidate{cand("b", 1, 5), cand("a", 1, 0)},
		},
		{
			name: "after a pick, an org still waiting holds the others to the busy limit",
			candidates: []shadowTaskCandidate{
				cand("a", 1, 0), cand("a", 2, 1), cand("b", 1, 5),
			},
			running: map[string]int{},
			limits:  limits,
			// a goes first (oldest); then b waits with none running, so a is at
			// its busy limit of one; once b runs, none waits and a may run two.
			want: []shadowTaskCandidate{cand("a", 1, 0), cand("b", 1, 5), cand("a", 2, 1)},
		},
		{
			name:       "a running org is held to the busy limit while another waits",
			candidates: []shadowTaskCandidate{cand("a", 1, 0), cand("b", 1, 5)},
			running:    map[string]int{"a": 1},
			limits:     ShadowScanClaimLimits{Slots: 1, OrgLimit: 2, OrgBusyLimit: 1},
			want:       []shadowTaskCandidate{cand("b", 1, 5)},
		},
		{
			name:       "an org running above its limit gets nothing, and stops no task",
			candidates: []shadowTaskCandidate{cand("a", 1, 0), cand("b", 1, 5), cand("b", 2, 6), cand("b", 3, 7)},
			running:    map[string]int{"a": 3},
			limits:     limits,
			want:       []shadowTaskCandidate{cand("b", 1, 5), cand("b", 2, 6)},
		},
		{
			name: "slots bound the picks",
			candidates: []shadowTaskCandidate{
				cand("a", 1, 0), cand("a", 2, 1), cand("b", 1, 2), cand("b", 2, 3),
			},
			running: map[string]int{},
			limits:  ShadowScanClaimLimits{Slots: 3, OrgLimit: 2, OrgBusyLimit: 1},
			want:    []shadowTaskCandidate{cand("a", 1, 0), cand("b", 1, 2), cand("a", 2, 1)},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var want []uuid.UUID
			for _, c := range tc.want {
				want = append(want, id(c))
			}
			assert.Equal(t, want, pickShadowScanTasks(tc.candidates, tc.running, tc.limits))
		})
	}
}
