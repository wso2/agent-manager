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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

const (
	// deleteTimeout bounds one agent's span delete.
	deleteTimeout = time.Minute
	// reportInterval is how often the reporter reports the store's health.
	reportInterval = 30 * time.Second
	// standByPoll is how often the reporter looks for the channel while it is closed.
	standByPoll = time.Second
	// newestSpanWindow is how far back the report looks for the newest span.
	newestSpanWindow = 24 * time.Hour
	// clockAhead is how far after now a span may be stamped and still count,
	// for a sender's clock slightly ahead.
	clockAhead = time.Minute
	// storeCheckTimeout bounds the report's store query.
	storeCheckTimeout = 4 * time.Second
)

// Deleter deletes the spans of the deleted agents amp-api names on the channel, as the cleaner login.
type Deleter struct {
	cleaner store.Cleaner
	log     *slog.Logger
}

// NewDeleter deletes through cleaner; with none it confirms each message and deletes nothing.
func NewDeleter(cleaner store.Cleaner, log *slog.Logger) *Deleter {
	return &Deleter{cleaner: cleaner, log: log}
}

// AgentDeleted handles an agent.deleted message: it deletes the agent's spans, and fails so the delete is tried again.
func (d *Deleter) AgentDeleted(ctx context.Context, msg obsproto.Message) error {
	var agent obsproto.AgentDeleted
	if err := json.Unmarshal(msg.Body, &agent); err != nil || agent.OrgID == "" || agent.AgentID == "" {
		d.log.Warn("observability-query: dropped an agent.deleted message that names no organization and agent", "message", msg.ID)
		return nil
	}
	if d.cleaner == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, deleteTimeout)
	defer cancel()
	if err := d.cleaner.DeleteAgent(ctx, agent.OrgID, agent.AgentID); err != nil {
		return fmt.Errorf("deleting the spans of agent %s in organization %s: %w", agent.AgentID, agent.OrgID, err)
	}
	d.log.Info("observability-query: deleted an agent's spans", "message", msg.ID, "org", agent.OrgID, "agent", agent.AgentID)
	return nil
}

// Reporter reports the store's health to amp-api: whether it answers, its
// newest span of the last day, and how long ago the older of amp-api's keys
// and the identity provider's were last loaded or fetched good.
type Reporter struct {
	channel  *Channel
	name     string
	traces   store.TraceStore
	keys     *Keys
	userKeys *Keys
	log      *slog.Logger
	now      func() time.Time
}

// NewReporter reports the health of the store named name. userKeys are the
// identity provider's keys, nil when none is set.
func NewReporter(channel *Channel, name string, traces store.TraceStore, keys, userKeys *Keys, log *slog.Logger) *Reporter {
	return &Reporter{channel: channel, name: name, traces: traces, keys: keys, userKeys: userKeys, log: log, now: time.Now}
}

// Run sends a report on the channel every reportInterval until ctx ends, and at once when the channel opens.
func (r *Reporter) Run(ctx context.Context) {
	for {
		wait := reportInterval
		if !r.channel.ready() {
			wait = standByPoll
		} else if rep := r.report(ctx); ctx.Err() != nil {
			// The store's check was cut short by the stop: its result is no report.
			return
		} else if err := r.channel.Send(obsproto.KindHealthReport, rep); errors.Is(err, errNotConnected) {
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
