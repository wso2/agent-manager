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

package modelv1_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/modelv1"
)

// A refusal reads as its message, and errors.As finds it with its code and data.
func TestRefusal(t *testing.T) {
	var err error = &modelv1.Refusal{Code: "MODEL_ENDPOINT_UNSERVABLE", Message: "partners can't serve it", Data: 1}
	assert.Equal(t, "partners can't serve it", err.Error())
	var r *modelv1.Refusal
	assert.True(t, errors.As(err, &r))
	assert.Equal(t, "MODEL_ENDPOINT_UNSERVABLE", r.Code)
	assert.Equal(t, 1, r.Data)
}
