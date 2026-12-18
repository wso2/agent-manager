// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package growthanalytics

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestDeliveryAccounting(t *testing.T) {
	var stats deliveryStats
	slots := make(chan struct{}, 1)
	unexpected := func(context.Context) error { t.Error("unexpected send"); return nil }
	stats.submit(t.Context(), slots, 2, false, unexpected)
	slots <- struct{}{}
	stats.submit(t.Context(), slots, 3, true, unexpected)
	<-slots
	for i, send := range []func(context.Context) error{
		func(context.Context) error { return nil },
		func(context.Context) error { return errors.New("collector unavailable") },
		func(context.Context) error { panic("send") },
		func(context.Context) error { return context.DeadlineExceeded },
	} {
		stats.submit(t.Context(), slots, i+1, true, send)
		// Acquiring the only slot synchronizes with completion of the detached send.
		select {
		case slots <- struct{}{}:
			<-slots
		case <-time.After(time.Second):
			t.Fatal("delivery slot leaked")
		}
	}
	if stats.attempted.Load() != 15 || stats.delivered.Load() != 1 || stats.dropped.Load() != 5 || stats.failed.Load() != 9 {
		t.Fatalf("attempted=%d delivered=%d dropped=%d failed=%d", stats.attempted.Load(), stats.delivered.Load(), stats.dropped.Load(), stats.failed.Load())
	}
}

func TestDeliveryLogCorrelation(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	ctx := context.WithValue(t.Context(), utils.CorrelationIdCtxKey(), "request-42")
	ctx = logger.WithLogger(ctx, slog.Default().With("path", "/orgs/private-name"))
	ctx = deliveryContext(ctx, "feature", "amp.connections.project-mcp-proxy", "org_id", "tenant")
	var stats deliveryStats
	slots := make(chan struct{}, 1)
	stats.submit(ctx, slots, 1, true, func(context.Context) error { return errors.New("collector unavailable") })
	select {
	case slots <- struct{}{}:
		<-slots
	case <-time.After(time.Second):
		t.Fatal("delivery did not finish")
	}
	for _, field := range []string{"correlation_id=request-42", "org_id=tenant", "feature=amp.connections.project-mcp-proxy", "reason=collector_error"} {
		if !strings.Contains(output.String(), field) {
			t.Errorf("missing %q in %q", field, output.String())
		}
	}
	if strings.Contains(output.String(), "private-name") {
		t.Error("concrete path reached delivery log")
	}
}
