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
	"context"
	"errors"
	"log/slog"
	"sync/atomic"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Count records, not HTTP requests. A console batch may contain many actions.
// Transport is fixed at initialization, never derived from a caller-supplied label.
type deliveryStats struct {
	transport                             string
	attempted, delivered, failed, dropped atomic.Uint64
}

var (
	restDelivery    = deliveryStats{transport: "rest"}
	mcpDelivery     = deliveryStats{transport: "mcp"}
	consoleDelivery = deliveryStats{transport: "console"}
)

// The general request logger also carries the concrete URL path. Keep only
// correlation and the explicitly supplied analytics fields on delivery logs.
func deliveryContext(ctx context.Context, fields ...any) context.Context {
	log := slog.Default().With("correlation_id", utils.GetCorrelationId(ctx))
	return logger.WithLogger(ctx, log.With(fields...))
}

// submit never queues or retries. Acquire before spawning so a slow collector
// bounds both the number of active clients and the number of goroutines.
func (d *deliveryStats) submit(ctx context.Context, slots chan struct{}, count int, authorized bool, send func(context.Context) error) {
	if count <= 0 {
		return
	}
	n := uint64(count)
	d.attempted.Add(n)
	if !authorized {
		d.record(ctx, "missing_credentials", n, &d.dropped)
		return
	}
	select {
	case slots <- struct{}{}:
	default:
		d.record(ctx, "pool_full", n, &d.dropped)
		return
	}
	go func() {
		defer func() { <-slots }()
		defer func() {
			if recover() != nil {
				d.record(ctx, "sender_panic", n, &d.failed)
			}
		}()
		sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), eventSendTimeout)
		defer cancel()
		if err := send(sendCtx); err != nil {
			if errors.Is(err, context.DeadlineExceeded) || sendCtx.Err() != nil {
				d.record(ctx, "timeout", n, &d.failed)
			} else {
				d.record(ctx, "collector_error", n, &d.failed, "error", err)
			}
			return
		}
		d.record(ctx, "delivered", n, &d.delivered)
	}()
}

func (d *deliveryStats) record(ctx context.Context, reason string, n uint64, counter *atomic.Uint64, details ...any) {
	counter.Add(n)
	level := slog.LevelDebug
	if reason != "delivered" {
		level = slog.LevelWarn
	}
	attrs := []any{
		"transport", d.transport, "reason", reason, "records", n,
		"attempted", d.attempted.Load(), "delivered", d.delivered.Load(),
		"failed", d.failed.Load(), "dropped", d.dropped.Load(),
	}
	logger.GetLogger(ctx).Log(ctx, level, "growthanalytics: collector delivery", append(attrs, details...)...)
}
