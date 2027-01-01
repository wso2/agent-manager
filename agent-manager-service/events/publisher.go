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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	// publishTimeout bounds a publication to the bus, and an insert whose
	// caller waits for it and can replay the event if it fails.
	publishTimeout = 5 * time.Second
	// backgroundInsertTimeout bounds an insert nobody waits for, including its
	// wait for a turn. It is longer than publishTimeout because no client is
	// held up by it and its event has no other source to replay from: riding
	// out a slow database or a failover costs nothing, giving up loses the
	// event.
	backgroundInsertTimeout = 15 * time.Second
	// maxBackgroundInserts bounds the background inserts in progress, and so
	// the database connections they hold.
	maxBackgroundInserts = 16
	// maxBackgroundEvents bounds the events held in memory: those being
	// inserted and those waiting for their turn.
	maxBackgroundEvents = 256
	// maxPublishWait bounds how long PublishInBackground holds its caller up
	// when that many events are held already.
	maxPublishWait = time.Second
	// insertStatsInterval is how often insert latency and failures are logged.
	insertStatsInterval = time.Minute
)

// Publisher records events for delivery.
type Publisher interface {
	// Publish durably accepts an event or returns an error. Callers with a
	// replayable source must not mark the source complete until it succeeds.
	Publish(ctx context.Context, e Event) error
	// PublishInBackground records an event after the caller has moved on, for
	// callers that cannot act on a failure: it is logged. It returns at once
	// unless too many events are already being recorded, in which case it
	// waits a moment for one of them to finish before giving e up.
	PublishInBackground(ctx context.Context, e Event)
}

type NoopPublisher struct{}

func (NoopPublisher) Publish(context.Context, Event) error { return nil }

func (NoopPublisher) PublishInBackground(context.Context, Event) {}

// AsyncPublisher stores events in the durable outbox and drains it to the bus
// in the background. Bus outages and restarts do not discard accepted events.
type AsyncPublisher struct {
	bus     Bus
	outbox  Outbox
	logger  *slog.Logger
	wg      sync.WaitGroup
	cancel  context.CancelFunc
	ctx     context.Context
	mu      sync.Mutex
	started bool
	stopped bool

	// held has a slot for each event held in memory and inserts one for each
	// background insert in progress. inserting waits for them all on Stop.
	held      chan struct{}
	inserts   chan struct{}
	inserting sync.WaitGroup
	stats     insertStats
}

func NewAsyncPublisher(bus Bus, outbox Outbox, logger *slog.Logger) *AsyncPublisher {
	ctx, cancel := context.WithCancel(context.Background())
	return &AsyncPublisher{
		bus: bus, outbox: outbox, logger: logger, ctx: ctx, cancel: cancel,
		held:    make(chan struct{}, maxBackgroundEvents),
		inserts: make(chan struct{}, maxBackgroundInserts),
	}
}

func (p *AsyncPublisher) Start() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.stopped {
		return
	}
	p.started = true
	ctx := p.ctx
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		stats := time.NewTicker(insertStatsInterval)
		defer stats.Stop()
		for {
			// A full batch published cleanly means more may be waiting: keep
			// going rather than draining one batch per tick.
			for more := true; more; {
				more = p.drain(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-stats.C:
				p.logInsertStats()
			case <-ticker.C:
			}
		}
	}()
}

// Stop ends the draining and waits for the events held in memory, so an event
// accepted before shutdown is in the outbox for the next start. The wait is
// bounded: each event has its own deadline, set when it was accepted.
func (p *AsyncPublisher) Stop() {
	p.mu.Lock()
	p.stopped = true
	p.cancel()
	p.mu.Unlock()
	p.wg.Wait()
	p.inserting.Wait()
	p.logInsertStats()
}

func (p *AsyncPublisher) Publish(ctx context.Context, e Event) error {
	ctx, cancel := detached(ctx, publishTimeout)
	defer cancel()
	return p.insert(ctx, e)
}

// detached returns a context that ends after timeout but not with ctx: a
// client that disconnects, or a request that ends, must not cancel recording
// the operation it completed.
func detached(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

func (p *AsyncPublisher) PublishInBackground(ctx context.Context, e Event) {
	p.mu.Lock()
	stopped := p.stopped
	if !stopped {
		p.inserting.Add(1)
	}
	p.mu.Unlock()
	if stopped {
		// Nothing would wait for a background insert any more.
		p.insertLogged(ctx, e)
		return
	}
	if !p.hold() {
		p.inserting.Done()
		p.stats.record(maxPublishWait, false)
		p.logLost(ctx, e, maxPublishWait, errTooManyEvents)
		return
	}
	go func() {
		defer func() { <-p.held; p.inserting.Done() }()
		p.insertLogged(ctx, e)
	}()
}

var errTooManyEvents = errors.New("too many events are waiting to be recorded")

// hold takes a slot for an event, waiting up to maxPublishWait for one.
func (p *AsyncPublisher) hold() bool {
	select {
	case p.held <- struct{}{}:
		return true
	default:
	}
	timer := time.NewTimer(maxPublishWait)
	defer timer.Stop()
	select {
	case p.held <- struct{}{}:
		return true
	case <-timer.C:
		return false
	}
}

// insertLogged inserts an event whose caller cannot act on a failure, or on a
// panic, which outside a request's goroutine would end the process.
func (p *AsyncPublisher) insertLogged(ctx context.Context, e Event) {
	started := time.Now()
	var err error
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
		if err != nil {
			p.logLost(ctx, e, time.Since(started), err)
		}
	}()
	insertCtx, cancel := detached(ctx, backgroundInsertTimeout)
	defer cancel()
	err = p.insertInTurn(insertCtx, e)
}

func (p *AsyncPublisher) logLost(ctx context.Context, e Event, took time.Duration, err error) {
	p.logger.ErrorContext(ctx, "Failed to persist event; it will not be delivered",
		"eventId", e.ID, "type", e.Name(), "orgId", e.OrgID,
		"durationMs", took.Milliseconds(), "error", err)
}

// insertInTurn inserts e once fewer than maxBackgroundInserts others are in
// progress.
func (p *AsyncPublisher) insertInTurn(ctx context.Context, e Event) error {
	select {
	case p.inserts <- struct{}{}:
	default:
		p.stats.waited()
		started := time.Now()
		select {
		case p.inserts <- struct{}{}:
		case <-ctx.Done():
			p.stats.record(time.Since(started), false)
			return fmt.Errorf("event %s did not get its turn to be persisted: %w", e.ID, ctx.Err())
		}
	}
	defer func() { <-p.inserts }()
	return p.insert(ctx, e)
}

// insert writes e to the outbox.
func (p *AsyncPublisher) insert(ctx context.Context, e Event) error {
	started, saved := time.Now(), false
	defer func() { p.stats.record(time.Since(started), saved) }()
	if err := p.outbox.Put(ctx, e); err != nil {
		return fmt.Errorf("failed to persist event %s: %w", e.ID, err)
	}
	saved = true
	return nil
}

// insertStats accumulates outbox insert measurements between two log lines.
type insertStats struct {
	mu                       sync.Mutex
	inserted, failed, atFull int
	total, longest           time.Duration
}

func (s *insertStats) record(took time.Duration, saved bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if saved {
		s.inserted++
	} else {
		s.failed++
	}
	s.total += took
	s.longest = max(s.longest, took)
}

// waited counts an event that found every background insert slot taken.
func (s *insertStats) waited() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.atFull++
}

// logInsertStats logs the measurements since the last call and starts over.
// It logs nothing when nothing was inserted.
func (p *AsyncPublisher) logInsertStats() {
	s := &p.stats
	s.mu.Lock()
	inserted, failed, atFull, total, longest := s.inserted, s.failed, s.atFull, s.total, s.longest
	s.inserted, s.failed, s.atFull, s.total, s.longest = 0, 0, 0, 0, 0
	s.mu.Unlock()
	count := inserted + failed
	if count == 0 {
		return
	}
	level := slog.LevelInfo
	if failed > 0 {
		level = slog.LevelWarn
	}
	p.logger.Log(context.Background(), level, "Event outbox inserts",
		"inserted", inserted, "failed", failed, "waitedAtLimit", atFull,
		"avgMs", (total / time.Duration(count)).Milliseconds(), "maxMs", longest.Milliseconds())
}

// drain publishes one claimed batch. It reports whether the batch was full
// and published without failures, so another batch is worth claiming now.
func (p *AsyncPublisher) drain(ctx context.Context) bool {
	pending, err := p.outbox.Claim(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.logger.Error("Failed to claim event outbox", "error", err)
		}
		return false
	}
	more := len(pending) >= OutboxBatchSize
	for _, item := range pending {
		if ctx.Err() != nil {
			return false
		}
		var e Event
		if err := json.Unmarshal(item.Body, &e); err != nil {
			p.logger.Error("Invalid event in outbox", "eventId", item.ID, "error", err)
			_ = p.outbox.Retry(ctx, item)
			more = false
			continue
		}
		publishCtx, cancel := context.WithTimeout(ctx, publishTimeout)
		err := p.bus.PublishEvent(publishCtx, e, item.Body)
		cancel()
		if err != nil {
			p.logger.Warn("Event publication failed; retained for retry", "eventId", item.ID, "error", err)
			if err := p.outbox.Retry(ctx, item); err != nil {
				p.logger.Error("Failed to release event claim", "eventId", item.ID, "error", err)
			}
			more = false
			continue
		}
		if err := p.outbox.Complete(ctx, item); err != nil {
			p.logger.Error("Failed to complete event publication; will retry", "eventId", item.ID, "error", err)
			more = false
		}
	}
	return more
}
