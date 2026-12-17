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

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

const (
	// deleteTimeout bounds one agent's score and span delete.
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

// Deleter deletes the scores and spans of the deleted agents amp-api names on the channel, as the cleaner login.
type Deleter struct {
	cleaner store.Cleaner
	orgs    *Orgs
	log     *slog.Logger
}

// NewDeleter deletes scores and spans through cleaner.
func NewDeleter(cleaner store.Cleaner, log *slog.Logger) *Deleter {
	return &Deleter{cleaner: cleaner, log: log}
}

// AgentDeletes handles agent.deleted: settings drops the agent's monitors, then deleter, when there is a cleaner login,
// deletes its scores and spans. With none the message stays waiting in amp-api, unconfirmed, until a cleaner login is set.
func AgentDeletes(settings *Settings, deleter *Deleter) Handler {
	return func(ctx context.Context, msg obsproto.Message) error {
		if err := settings.AgentDeleted(ctx, msg); err != nil {
			return err
		}
		if deleter == nil {
			return errLeaveWaiting
		}
		return deleter.AgentDeleted(ctx, msg)
	}
}

// ServeOnly has d delete scores and spans only of the organizations the plane serves.
func (d *Deleter) ServeOnly(orgs *Orgs) *Deleter {
	d.orgs = orgs
	return d
}

// AgentDeleted handles an agent.deleted message: it deletes the agent's scores, then its spans, and fails so the
// delete is tried again; a second delete finds nothing and succeeds.
func (d *Deleter) AgentDeleted(ctx context.Context, msg obsproto.Message) error {
	var agent obsproto.AgentDeleted
	if err := json.Unmarshal(msg.Body, &agent); err != nil || agent.OrgID == "" || agent.AgentID == "" {
		d.log.Warn("observability-query: dropped an agent.deleted message that names no organization and agent", "message", msg.ID)
		return nil
	}
	if d.orgs != nil && !d.orgs.Serves(agent.OrgID) {
		d.log.Warn("observability-query: dropped an agent.deleted message for an organization this plane doesn't serve",
			"message", msg.ID, "org", agent.OrgID)
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, deleteTimeout)
	defer cancel()
	if err := d.cleaner.DeleteAgentScores(ctx, agent.OrgID, agent.AgentID); err != nil {
		return fmt.Errorf("deleting the scores of agent %s in organization %s: %w", agent.AgentID, agent.OrgID, err)
	}
	if err := d.cleaner.DeleteAgent(ctx, agent.OrgID, agent.AgentID); err != nil {
		return fmt.Errorf("deleting the spans of agent %s in organization %s: %w", agent.AgentID, agent.OrgID, err)
	}
	d.log.Info("observability-query: deleted an agent's scores and spans", "message", msg.ID, "org", agent.OrgID, "agent", agent.AgentID)
	return nil
}

// Reporter reports the store's health to amp-api: whether it answers, its
// newest span of the last day, and how long ago the public keys that check
// user tokens were last fetched good.
type Reporter struct {
	channel *Channel
	name    string
	traces  store.TraceStore
	keys    *Keys
	log     *slog.Logger
	now     func() time.Time
	// runners and runs are set by ReportRuns.
	runners *Runners
	runs    *gorm.DB
}

// NewReporter reports the health of the store named name; keys check user
// tokens.
func NewReporter(channel *Channel, name string, traces store.TraceStore, keys *Keys, log *slog.Logger) *Reporter {
	return &Reporter{channel: channel, name: name, traces: traces, keys: keys, log: log, now: time.Now}
}

// ReportRuns adds to each report when a runner last asked runners for work and how many runs in db wait for one.
func (r *Reporter) ReportRuns(runners *Runners, db *gorm.DB) *Reporter {
	r.runners, r.runs = runners, db
	return r
}

// runsWaiting adds to rep when a runner last asked for work and how many runs wait.
func (r *Reporter) runsWaiting(ctx context.Context, rep *obsproto.Report, now time.Time) {
	if r.runners == nil {
		return
	}
	if asked := r.runners.LastAsked(); !asked.IsZero() {
		ago := max(int64(now.Sub(asked).Seconds()), 0)
		rep.RunnerAskedAgeSeconds = &ago
	}
	ctx, cancel := context.WithTimeout(ctx, storeCheckTimeout)
	defer cancel()
	var waiting int64
	if err := r.runs.WithContext(ctx).Model(&runRow{}).Where("state = ?", runPending).Count(&waiting).Error; err != nil {
		r.log.WarnContext(ctx, "observability-query: counting the waiting runs failed", "error", err)
		return
	}
	rep.RunsWaiting = &waiting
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
// never its text. The keys' age is from their last good fetch, or from start
// before one.
func (r *Reporter) report(ctx context.Context) obsproto.Report {
	now := r.now()
	rep := obsproto.Report{Store: r.name, KeysFileAgeSeconds: max(int64(now.Sub(r.keys.checkedAt()).Seconds()), 0)}
	r.runsWaiting(ctx, &rep, now)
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
