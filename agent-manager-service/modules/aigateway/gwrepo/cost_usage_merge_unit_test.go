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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// Amounts are decimal strings compared as numbers, never as text or floats; the cost and
// each count keep their own highest value.
func TestHighestCostTotals_ComparesAmountsAsNumbers(t *testing.T) {
	key := uuid.New()
	month := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	got, err := highestCostTotals("org", []gwmodels.CostUsage{
		{CostKey: key, Month: month, Source: "s", Cost: "9.9", MissingPriceRequests: 2},
		{CostKey: key, Month: month, Source: "s", Cost: "100000", UsageUnavailableRequests: 3},
		{CostKey: key, Month: month, Source: "s", Cost: "100000.000000000001"},
	}, time.Now())
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "100000.000000000001", got[0].Cost, "a float would not tell the two apart")
	assert.EqualValues(t, 2, got[0].MissingPriceRequests)
	assert.EqualValues(t, 3, got[0].UsageUnavailableRequests)
	assert.Equal(t, "org", got[0].OUID, "the organization is the batch's, whatever the rows say")
}

func TestHighestCostTotals_OneRowPerSourceOrderedByMonthKeyAndSource(t *testing.T) {
	a, b := uuid.MustParse("00000000-0000-4000-8000-000000000001"), uuid.MustParse("00000000-0000-4000-8000-000000000002")
	nov, oct := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	got, err := highestCostTotals("org", []gwmodels.CostUsage{
		{CostKey: b, Month: nov, Source: "s", Cost: "1"},
		{CostKey: a, Month: nov, Source: "t", Cost: "1.10"},
		{CostKey: b, Month: oct, Source: "s", Cost: "2"},
		{CostKey: a, Month: nov, Source: "s", Cost: "0.90"},
	}, time.Now())
	require.NoError(t, err)
	order := []string{}
	for _, r := range got {
		order = append(order, r.Month.Format("01")+" "+r.CostKey.String()[35:]+" "+r.Source+" "+r.Cost)
	}
	assert.Equal(t, []string{"10 2 s 2", "11 1 s 0.9", "11 1 t 1.1", "11 2 s 1"}, order)

	_, err = highestCostTotals("org", []gwmodels.CostUsage{{CostKey: a, Month: nov, Source: "s", Cost: "x"}}, time.Now())
	assert.Error(t, err)
}
