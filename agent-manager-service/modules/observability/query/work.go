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

package query

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

const (
	// leaseInterval is how often the deleter asks for delete tasks.
	leaseInterval = 5 * time.Second
	// deleteTimeout bounds one agent's span delete.
	deleteTimeout = time.Minute
	// reportInterval is how often the reporter reports the store's health.
	reportInterval = 30 * time.Second
	// standByPoll is how often the reporter looks for a token while the
	// session has none.
	standByPoll = time.Second
	// newestSpanWindow is how far back the report looks for the newest span.
	newestSpanWindow = 24 * time.Hour
	// clockAhead is how far after now a span may be stamped and still count,
	// for a sender's clock slightly ahead.
	clockAhead = time.Minute
	// storeCheckTimeout bounds the report's store query.
	storeCheckTimeout = 4 * time.Second
)

// Deleter deletes the spans of deleted agents: it leases the tasks the core
// queues, deletes each agent's spans as the cleaner login, then marks the
// task done. A task it doesn't finish is leased again once its lease expires.
type Deleter struct {
	session *Session
	cleaner store.Cleaner
	log     *slog.Logger
	now     func() time.Time
}

// NewDeleter deletes through cleaner the tasks session leases.
func NewDeleter(session *Session, cleaner store.Cleaner, log *slog.Logger) *Deleter {
	return &Deleter{session: session, cleaner: cleaner, log: log, now: time.Now}
}

// Run leases and runs tasks until ctx ends.
func (d *Deleter) Run(ctx context.Context) {
	t := time.NewTicker(leaseInterval)
	defer t.Stop()
	for {
		if d.once(ctx) && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// once leases tasks and runs them; true when it got a full lease and
// deleted at least one agent's spans, so more may be waiting and the store
// answers.
func (d *Deleter) once(ctx context.Context) bool {
	var lease obsproto.LeaseResponse
	err := d.session.Call(ctx, obsproto.EndpointLease, obsproto.LeaseRequest{Max: obsproto.MaxLease}, &lease)
	if err != nil {
		if !errors.Is(err, errStandBy) && ctx.Err() == nil {
			d.log.Warn("observability-query: leasing span deletes failed", "error", err)
		}
		return false
	}
	deleted := false
	for _, task := range lease.Tasks {
		if ctx.Err() != nil {
			return false
		}
		if d.run(ctx, task) {
			deleted = true
		}
	}
	return deleted && len(lease.Tasks) >= obsproto.MaxLease
}

// run deletes one task's spans and marks it done, and reports whether the
// spans were deleted; on failure it leaves the task to be leased again. A
// task whose lease has passed is skipped, since another instance may hold it
// now, and a delete stops when its lease ends.
func (d *Deleter) run(ctx context.Context, task obsproto.DeleteTask) bool {
	left := task.LeaseExpires.Sub(d.now())
	if left <= 0 {
		d.log.Warn("observability-query: skipped a span delete whose lease had passed; it is leased again",
			"task", task.ID, "org", task.OrgID, "agent", task.AgentID)
		return false
	}
	dctx, cancel := context.WithTimeout(ctx, min(deleteTimeout, left))
	err := d.cleaner.DeleteAgent(dctx, task.OrgID, task.AgentID)
	cancel()
	if err != nil {
		d.log.Warn("observability-query: deleting an agent's spans failed; it is retried when its lease expires",
			"task", task.ID, "org", task.OrgID, "agent", task.AgentID, "attempt", task.Attempt, "error", err)
		return false
	}
	if err := d.session.Call(ctx, obsproto.EndpointDone, obsproto.DoneRequest{ID: task.ID, LeaseID: task.LeaseID}, nil); err != nil {
		d.log.Warn("observability-query: marking a span delete done failed; it is repeated when its lease expires",
			"task", task.ID, "error", err)
		return true
	}
	d.log.Info("observability-query: deleted an agent's spans", "task", task.ID, "org", task.OrgID, "agent", task.AgentID)
	return true
}

// Reporter reports the store's health to the core: whether it answers, its
// newest span of the last day, and how long ago the older of amp-api's keys
// and the identity provider's were last loaded or fetched good.
type Reporter struct {
	session  *Session
	name     string
	traces   store.TraceStore
	keys     *Keys
	userKeys *Keys
	log      *slog.Logger
	now      func() time.Time
}

// NewReporter reports the health of the store named name. userKeys are the
// identity provider's keys, nil when none is set.
func NewReporter(session *Session, name string, traces store.TraceStore, keys, userKeys *Keys, log *slog.Logger) *Reporter {
	return &Reporter{session: session, name: name, traces: traces, keys: keys, userKeys: userKeys, log: log, now: time.Now}
}

// Run reports every reportInterval until ctx ends. While the session has
// no token it waits for one, so a report follows the first heartbeat.
func (r *Reporter) Run(ctx context.Context) {
	for {
		wait := reportInterval
		if !r.session.ready() {
			wait = standByPoll
		} else if err := r.session.Call(ctx, obsproto.EndpointReport, r.report(ctx), nil); errors.Is(err, errStandBy) {
			wait = standByPoll
		} else if err != nil && ctx.Err() == nil {
			r.log.Warn("observability-query: reporting the store's health failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// report is the store's health now. A store error is reported as a code,
// never its text. The keys' age is the older of amp-api's keys and the
// identity provider's, each from its last good fetch, or from start before one.
func (r *Reporter) report(ctx context.Context) obsproto.Report {
	now := r.now()
	checked := r.keys.checkedAt()
	if r.userKeys != nil {
		if c := r.userKeys.checkedAt(); c.Before(checked) {
			checked = c
		}
	}
	rep := obsproto.Report{Store: r.name, KeysFileAgeSeconds: max(int64(now.Sub(checked).Seconds()), 0)}
	reader, ok := r.traces.(store.NewestSpanReader)
	if !ok {
		return rep
	}
	reachable := true
	rep.StoreReachable = &reachable
	ctx, cancel := context.WithTimeout(ctx, storeCheckTimeout)
	defer cancel()
	// A span stamped further ahead, by a clock running ahead, isn't counted.
	newest, err := reader.NewestSpan(ctx, now.Add(-newestSpanWindow), now.Add(clockAhead))
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		reachable, rep.Error = false, obsproto.ErrorTimeout
	case err != nil:
		reachable, rep.Error = false, obsproto.ErrorUnreachable
	case !newest.IsZero():
		newest = newest.UTC()
		rep.NewestSpan = &newest
	}
	return rep
}
