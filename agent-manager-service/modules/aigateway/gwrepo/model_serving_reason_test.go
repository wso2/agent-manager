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
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

func TestModelServingReasonAndAckDetail(t *testing.T) {
	if got := ModelServingReason(nil); got != "" {
		t.Fatalf("served everywhere: %q", got)
	}
	got := ModelServingReason([]gwmodels.ModelNotServed{{Endpoint: "partners", Reason: "a"}, {Endpoint: "edge", Reason: "b"}})
	if got != "NOT_SERVED_ON_ENDPOINTS: partners: a; edge: b" {
		t.Fatalf("reason %q", got)
	}
	if got := ackFailureReason(gwmodels.DeploymentAck{ErrorCode: "GATEWAY_PROCESSING_ERROR"}); got != "GATEWAY_PROCESSING_ERROR" {
		t.Fatalf("code only: %q", got)
	}
	long := ackFailureReason(gwmodels.DeploymentAck{ErrorCode: "MODEL_VALIDATION_FAILED", ErrorMessage: strings.Repeat("x", 5000)})
	if !strings.HasPrefix(long, "MODEL_VALIDATION_FAILED: ") || len([]rune(long)) > maxStatusReason {
		t.Fatalf("a long detail must keep the code and be bounded: %d runes", len([]rune(long)))
	}
}
