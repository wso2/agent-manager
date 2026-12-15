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

package dbx_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

func TestLikePattern(t *testing.T) {
	tests := map[string]string{
		"a_b%c[d\\e":   `%a\_b\%c\[d\\e%`,
		"":             "%%",
		"test™®©":      "%test™®©%",
		"_' OR '1'='1": `%\_' OR '1'='1%`,
	}
	for in, want := range tests {
		assert.Equal(t, want, dbx.LikePattern(in), in)
	}
	long := strings.Repeat("%", 1000)
	assert.Equal(t, "%"+strings.Repeat(`\%`, 1000)+"%", dbx.LikePattern(long))
	assert.Equal(t, `ESCAPE '\'`, dbx.LikeEscape)
}
