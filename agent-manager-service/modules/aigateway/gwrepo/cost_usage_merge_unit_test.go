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

// Amounts are decimal strings added exactly, never as floats: a million increments of
// 0.000001 are 1, where a float64 sum is not.
func TestMergeCostIncrements_AMillionMillionthsAreExactlyOne(t *testing.T) {
	key := uuid.New()
	month := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	rows := make([]gwmodels.CostUsage, 1_000_000)
	for i := range rows {
		rows[i] = gwmodels.CostUsage{CostKey: key, Month: month, Cost: "0.000001", MissingPriceRequests: 1}
	}
	merged, err := mergeCostIncrements("org", rows, time.Now())
	require.NoError(t, err)
	require.Len(t, merged, 1)
	assert.Equal(t, "1", merged[0].Cost)
	assert.EqualValues(t, 1_000_000, merged[0].MissingPriceRequests)
	assert.Equal(t, "org", merged[0].OUID, "the organization is the batch's, whatever the rows say")

	var f float64
	for range rows {
		f += 0.000001
	}
	assert.NotEqual(t, 1.0, f, "a float sum would have drifted")
}

func TestMergeCostIncrements_OrdersByMonthThenKey(t *testing.T) {
	a, b := uuid.MustParse("00000000-0000-4000-8000-000000000001"), uuid.MustParse("00000000-0000-4000-8000-000000000002")
	nov, oct := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	merged, err := mergeCostIncrements("org", []gwmodels.CostUsage{
		{CostKey: b, Month: nov, Cost: "1"}, {CostKey: a, Month: nov, Cost: "1.10"}, {CostKey: b, Month: oct, Cost: "2"}, {CostKey: a, Month: nov, Cost: "0.9"},
	}, time.Now())
	require.NoError(t, err)
	require.Len(t, merged, 3)
	assert.Equal(t, []uuid.UUID{b, a, b}, []uuid.UUID{merged[0].CostKey, merged[1].CostKey, merged[2].CostKey})
	assert.Equal(t, "2", merged[1].Cost)
	_, err = mergeCostIncrements("org", []gwmodels.CostUsage{{CostKey: a, Month: nov, Cost: "x"}}, time.Now())
	assert.Error(t, err)
}
