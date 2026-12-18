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

package gwsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// UpdateAndSync with an expected placement refuses as a conflict once the placement differs, in either direction,
// and goes ahead when it matches in any order or case. Without one it never refuses.
func TestCheckExpectedPlacement(t *testing.T) {
	if err := checkExpectedPlacement(context.Background(), []string{"a"}); err != nil {
		t.Errorf("no expectation refused: %v", err)
	}
	ctx := ExpectPlacement(context.Background(), []string{"A", "b"})
	if err := checkExpectedPlacement(ctx, []string{"b", "a"}); err != nil {
		t.Errorf("the same placement refused: %v", err)
	}
	for _, current := range [][]string{{"a"}, {"a", "b", "c"}, {"a", "c"}, nil} {
		if err := checkExpectedPlacement(ctx, current); !errors.Is(err, ErrPlacementChanged) || !errors.Is(err, httpx.ErrConflict) {
			t.Errorf("placement %v: got %v, want a conflict", current, err)
		}
	}
	if err := checkExpectedPlacement(ExpectPlacement(context.Background(), nil), nil); err != nil {
		t.Errorf("an empty placement that stayed empty refused: %v", err)
	}
}

// An MCP proxy update with an expected revision goes ahead only while the proxy's artifact still has that updatedAt.
func TestCheckExpectedMCPProxyRevision(t *testing.T) {
	read := time.Date(2026, 12, 18, 10, 0, 0, 123000, time.UTC)
	proxy := &gwmodels.MCPProxy{Artifact: &gwmodels.Artifact{UpdatedAt: read}}
	if err := checkExpectedMCPProxyRevision(context.Background(), proxy); err != nil {
		t.Errorf("no expectation refused: %v", err)
	}
	if err := checkExpectedMCPProxyRevision(ExpectMCPProxyRevision(context.Background(), read.In(time.Local)), proxy); err != nil {
		t.Errorf("the same revision refused: %v", err)
	}
	stale := ExpectMCPProxyRevision(context.Background(), read.Add(-time.Second))
	if err := checkExpectedMCPProxyRevision(stale, proxy); !errors.Is(err, httpx.ErrConflict) {
		t.Errorf("a stale revision: got %v, want a conflict", err)
	}
	if err := checkExpectedMCPProxyRevision(stale, &gwmodels.MCPProxy{}); !errors.Is(err, httpx.ErrConflict) {
		t.Errorf("no artifact: got %v, want a conflict", err)
	}
}
