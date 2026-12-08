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

package connpool

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQueryContextReturnsCancellationWhenQueryIsSkipped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// A canceled query should return before accessing the underlying pool.
	pool := New(nil, RetryParams{})
	rows, err := pool.QueryContext(ctx, "SELECT 1")
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, rows)
}
