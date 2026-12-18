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

package controllers

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

// An offset the int32 lists take is kept; a larger one is refused before it can wrap around.
func TestListParamsOffsetFitsInt32(t *testing.T) {
	for _, tc := range []struct {
		offset string
		ok     bool
	}{
		{"0", true},
		{strconv.Itoa(math.MaxInt32), true},
		{strconv.Itoa(math.MaxInt32 + 1), false},
		{"-1", false},
	} {
		w := httptest.NewRecorder()
		_, offset, ok := listParams(w, httptest.NewRequest(http.MethodGet, "/llm-providers?offset="+tc.offset, nil))
		assert.Equal(t, tc.ok, ok, tc.offset)
		if tc.ok {
			assert.Equal(t, tc.offset, strconv.Itoa(offset))
		} else {
			assert.Equal(t, http.StatusBadRequest, w.Code, tc.offset)
		}
	}
}
