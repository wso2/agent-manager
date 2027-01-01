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

package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type publisherTestBus struct {
	Bus
	publish func(context.Context, Event, []byte) error
}

func (b publisherTestBus) PublishEvent(ctx context.Context, e Event, body []byte) error {
	return b.publish(ctx, e, body)
}

type publisherTestOutbox struct {
	put      func(context.Context, Event) error
	claim    func(context.Context) ([]PendingEvent, error)
	complete func(context.Context, PendingEvent) error
	retry    func(context.Context, PendingEvent) error
}

func (o publisherTestOutbox) Put(ctx context.Context, e Event) error { return o.put(ctx, e) }
func (o publisherTestOutbox) Claim(ctx context.Context) ([]PendingEvent, error) {
	return o.claim(ctx)
}

func (o publisherTestOutbox) Complete(ctx context.Context, e PendingEvent) error {
	return o.complete(ctx, e)
}

func (o publisherTestOutbox) Retry(ctx context.Context, e PendingEvent) error {
	return o.retry(ctx, e)
}

func publisherTestEvent() Event {
	return New("evt-durable", TypeMonitorRunSucceeded, ScopeAgent, "org", "project", "agent", time.Now())
}

func TestAsyncPublisher_PersistsBeforeStart(t *testing.T) {
	evt := publisherTestEvent()
	var stored Event
	outbox := publisherTestOutbox{put: func(ctx context.Context, e Event) error {
		require.NoError(t, ctx.Err())
		stored = e
		return nil
	}}
	// Neither a worker nor a reachable bus is needed to accept an event.
	p := NewAsyncPublisher(nil, outbox, slog.New(slog.DiscardHandler))
	require.NoError(t, p.Publish(context.Background(), evt))
	assert.Equal(t, evt, stored)
	p.Stop()
}

func TestAsyncPublisher_PersistenceFailureReachesCaller(t *testing.T) {
	storeErr := errors.New("database unavailable")
	outbox := publisherTestOutbox{put: func(context.Context, Event) error { return storeErr }}
	p := NewAsyncPublisher(nil, outbox, slog.New(slog.DiscardHandler))
	err := p.Publish(context.Background(), publisherTestEvent())
	assert.ErrorIs(t, err, storeErr)
	assert.ErrorContains(t, err, "evt-durable")
}

func TestAsyncPublisher_CallerCancellationDoesNotDiscardEvent(t *testing.T) {
	type contextKey struct{}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), contextKey{}, "correlation"))
	cancel()
	persisted := false
	outbox := publisherTestOutbox{put: func(saveCtx context.Context, _ Event) error {
		assert.NoError(t, saveCtx.Err())
		assert.Equal(t, "correlation", saveCtx.Value(contextKey{}))
		deadline, bounded := saveCtx.Deadline()
		assert.True(t, bounded)
		assert.LessOrEqual(t, time.Until(deadline), publishTimeout)
		persisted = true
		return nil
	}}
	p := NewAsyncPublisher(nil, outbox, slog.New(slog.DiscardHandler))
	require.NoError(t, p.Publish(ctx, publisherTestEvent()))
	assert.True(t, persisted)
}

func TestAsyncPublisher_RestartRetriesUnfinishedPublication(t *testing.T) {
	for _, failure := range []string{"publish", "complete"} {
		t.Run(failure, func(t *testing.T) {
			evt := publisherTestEvent()
			body, err := json.Marshal(evt)
			require.NoError(t, err)
			pending := []PendingEvent{{ID: evt.ID, Body: body, Lease: "lease"}}
			fail := true
			publishes, releases := 0, 0
			outbox := publisherTestOutbox{
				claim: func(context.Context) ([]PendingEvent, error) { return pending, nil },
				complete: func(_ context.Context, e PendingEvent) error {
					assert.Equal(t, pending[0], e)
					if fail && failure == "complete" {
						return errors.New("database unavailable")
					}
					pending = nil
					return nil
				},
				retry: func(_ context.Context, e PendingEvent) error {
					assert.Equal(t, pending[0], e)
					releases++
					return nil
				},
			}
			bus := publisherTestBus{publish: func(_ context.Context, e Event, raw []byte) error {
				publishes++
				assert.Equal(t, evt.ID, e.ID, "retries retain the deduplication key")
				assert.JSONEq(t, string(body), string(raw))
				if fail && failure == "publish" {
					return errors.New("NATS unavailable")
				}
				return nil
			}}
			p := NewAsyncPublisher(bus, outbox, slog.New(slog.DiscardHandler))
			p.drain(context.Background())
			require.Len(t, pending, 1, "an unconfirmed publication must remain durable")
			if failure == "publish" {
				assert.Equal(t, 1, releases)
			} else {
				assert.Zero(t, releases)
			}
			// A replacement process can claim the same durable item after its
			// lease is available; lease expiry itself is an outbox concern.
			fail = false
			restarted := NewAsyncPublisher(bus, outbox, slog.New(slog.DiscardHandler))
			restarted.drain(context.Background())
			assert.Empty(t, pending)
			assert.Equal(t, 2, publishes)
		})
	}
}

func TestAsyncPublisher_CancelledDrainLeavesClaimedEvents(t *testing.T) {
	evt := publisherTestEvent()
	body, err := json.Marshal(evt)
	require.NoError(t, err)
	pending := []PendingEvent{{ID: evt.ID, Body: body, Lease: "lease"}}
	ctx, cancel := context.WithCancel(context.Background())
	outbox := publisherTestOutbox{claim: func(context.Context) ([]PendingEvent, error) {
		cancel()
		return pending, nil
	}}
	// Any publication or completion would panic: none is configured.
	p := NewAsyncPublisher(nil, outbox, slog.New(slog.DiscardHandler))
	p.drain(ctx)
	assert.Len(t, pending, 1)
}

func TestAsyncPublisher_StopCancelsBlockedPublication(t *testing.T) {
	evt := publisherTestEvent()
	body, err := json.Marshal(evt)
	require.NoError(t, err)
	pending := []PendingEvent{{ID: evt.ID, Body: body, Lease: "lease"}}
	entered := make(chan struct{})
	outbox := publisherTestOutbox{
		claim: func(context.Context) ([]PendingEvent, error) { return pending, nil },
		retry: func(ctx context.Context, _ PendingEvent) error { return ctx.Err() },
	}
	bus := publisherTestBus{publish: func(ctx context.Context, _ Event, _ []byte) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}}
	p := NewAsyncPublisher(bus, outbox, slog.New(slog.DiscardHandler))
	p.Start()
	t.Cleanup(p.Stop)
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("publisher did not start draining")
	}
	stopped := make(chan struct{})
	go func() {
		p.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("Stop waited for publish timeout instead of cancelling")
	}
	assert.Len(t, pending, 1, "cancelled publication survives even if claim release fails")
}

func TestAsyncPublisher_DrainsBacklogWithoutWaitingForTicks(t *testing.T) {
	var queue []PendingEvent
	for i := range 3*OutboxBatchSize + 5 {
		e := New(fmt.Sprintf("evt-%d", i), TypeMonitorRunSucceeded, ScopeAgent, "org", "project", "agent", time.Now())
		body, err := json.Marshal(e)
		require.NoError(t, err)
		queue = append(queue, PendingEvent{ID: e.ID, Body: body, Lease: "lease"})
	}
	var mu sync.Mutex
	outbox := publisherTestOutbox{
		claim: func(context.Context) ([]PendingEvent, error) {
			mu.Lock()
			defer mu.Unlock()
			n := min(OutboxBatchSize, len(queue))
			batch := queue[:n]
			queue = queue[n:]
			return batch, nil
		},
		complete: func(context.Context, PendingEvent) error { return nil },
	}
	published := make(chan struct{}, len(queue))
	bus := publisherTestBus{publish: func(context.Context, Event, []byte) error {
		published <- struct{}{}
		return nil
	}}
	total := len(queue)
	p := NewAsyncPublisher(bus, outbox, slog.New(slog.DiscardHandler))
	p.Start()
	t.Cleanup(p.Stop)
	// The first tick is a second away: the whole backlog must go before it.
	deadline := time.After(500 * time.Millisecond)
	for range total {
		select {
		case <-published:
		case <-deadline:
			t.Fatal("the backlog was not drained in one pass")
		}
	}
}

func TestPublisherConcurrentStartStopPublish(t *testing.T) {
	for range 100 {
		outbox := publisherTestOutbox{
			put:   func(context.Context, Event) error { return nil },
			claim: func(context.Context) ([]PendingEvent, error) { return []PendingEvent{}, nil },
		}
		p := NewAsyncPublisher(nil, outbox, slog.New(slog.DiscardHandler))
		var wg sync.WaitGroup
		wg.Go(p.Start)
		wg.Go(p.Start)
		wg.Go(p.Stop)
		wg.Go(func() { _ = p.Publish(context.Background(), publisherTestEvent()) })
		wg.Go(func() { p.PublishInBackground(context.Background(), publisherTestEvent()) })
		wg.Wait()
		p.Start()
		p.Stop()
	}
}

func TestAsyncPublisher_BackgroundInsertsAreBounded(t *testing.T) {
	const extra = 5
	release := make(chan struct{})
	entered := make(chan struct{}, maxBackgroundInserts+extra)
	var mu sync.Mutex
	saved := map[string]bool{}
	outbox := publisherTestOutbox{put: func(_ context.Context, e Event) error {
		entered <- struct{}{}
		<-release
		mu.Lock()
		defer mu.Unlock()
		saved[e.ID] = true
		return nil
	}}
	p := NewAsyncPublisher(nil, outbox, slog.New(slog.DiscardHandler))
	send := func(i int) {
		e := publisherTestEvent()
		e.ID = fmt.Sprintf("evt-%d", i)
		p.PublishInBackground(context.Background(), e)
	}
	// Up to the limit the caller moves on while the inserts are held.
	for i := range maxBackgroundInserts {
		send(i)
		<-entered
	}
	// Past it the callers still move on, and no further insert starts.
	for i := range extra {
		send(maxBackgroundInserts + i)
	}
	require.Eventually(t, func() bool {
		p.stats.mu.Lock()
		defer p.stats.mu.Unlock()
		return p.stats.atFull == extra
	}, time.Second, time.Millisecond)
	assert.Empty(t, entered, "the limit holds")

	close(release)
	p.Stop()
	assert.Len(t, saved, maxBackgroundInserts+extra, "an event over the limit waits; it is not dropped")
}

func TestAsyncPublisher_CallersWaitOnlyBrieflyWhenTooManyEventsAreHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		outbox := publisherTestOutbox{put: func(ctx context.Context, _ Event) error {
			<-ctx.Done() // the database does not answer
			return ctx.Err()
		}}
		p := NewAsyncPublisher(nil, outbox, slog.New(slog.NewJSONHandler(&logs, nil)))
		started := time.Now()
		for range maxBackgroundEvents {
			p.PublishInBackground(context.Background(), publisherTestEvent())
		}
		assert.Zero(t, time.Since(started), "callers move on while events can be held")

		p.PublishInBackground(context.Background(), publisherTestEvent())
		assert.Equal(t, maxPublishWait, time.Since(started))

		p.Stop()
		assert.Equal(t, backgroundInsertTimeout, time.Since(started), "waiting for a turn does not extend the deadline")
		assert.Contains(t, logs.String(), errTooManyEvents.Error())
		assert.Equal(t, maxBackgroundEvents+1, strings.Count(logs.String(), "it will not be delivered"), "every lost event is logged")
	})
}

func TestAsyncPublisher_StopWaitsForBackgroundInserts(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	saved := false
	outbox := publisherTestOutbox{put: func(ctx context.Context, _ Event) error {
		close(entered)
		<-release
		saved = true
		return ctx.Err()
	}}
	p := NewAsyncPublisher(nil, outbox, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(context.Background())
	p.PublishInBackground(ctx, publisherTestEvent())
	cancel() // the request ends at once
	<-entered
	stopped := make(chan struct{})
	go func() { p.Stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("Stop returned with an insert still running")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-stopped
	assert.True(t, saved)
}

func TestAsyncPublisher_BackgroundPublishAfterStopInsertsBeforeReturning(t *testing.T) {
	saved := false
	outbox := publisherTestOutbox{put: func(context.Context, Event) error { saved = true; return nil }}
	p := NewAsyncPublisher(nil, outbox, slog.New(slog.DiscardHandler))
	p.Stop()
	p.PublishInBackground(context.Background(), publisherTestEvent())
	assert.True(t, saved, "nothing would wait for a later insert")
}

func TestAsyncPublisher_LogsInsertFailuresAndStats(t *testing.T) {
	for name, put := range map[string]func(context.Context, Event) error{
		"error": func(context.Context, Event) error { return errors.New("database unavailable") },
		"panic": func(context.Context, Event) error { panic("database unavailable") },
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			p := NewAsyncPublisher(nil, publisherTestOutbox{put: put}, slog.New(slog.NewJSONHandler(&logs, nil)))
			p.PublishInBackground(context.Background(), publisherTestEvent())
			p.Stop()
			var failure, stats map[string]any
			dec := json.NewDecoder(&logs)
			require.NoError(t, dec.Decode(&failure))
			require.NoError(t, dec.Decode(&stats))
			assert.Equal(t, "evt-durable", failure["eventId"])
			assert.Contains(t, failure["error"], "database unavailable")
			assert.Equal(t, "Event outbox inserts", stats["msg"])
			assert.EqualValues(t, 1, stats["failed"])
			assert.EqualValues(t, 0, stats["inserted"])
			assert.Contains(t, stats, "avgMs")
			assert.Contains(t, stats, "maxMs")
		})
	}
}
