// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const (
	// budgetWarningBatch bounds the deliveries one sweep reads.
	budgetWarningBatch = 500
	// budgetWarningRemember is how long the service remembers it queued a job, so it does not queue
	// the same one at every sweep while the delivery waits its turn.
	budgetWarningRemember = 10 * time.Minute
)

// BudgetWarningService warns when a budget's spend reaches a threshold of its limit. The usage
// write's transaction calls OnUsageChange for every row it changed; the warning's delivery rows are
// written in that same transaction, under a savepoint: a write that fails is reported again by the
// gateway and warns again, and a warning that cannot be queued does not undo the spend but is held
// in memory and queued at a later flush. Delivery then
// goes through the event dispatcher's queue, like a monitor alert's: the usage write tells the
// service once it is stored (OnUsageWritten), so a warning is sent when the write that raised it is
// stored, with no timer of its own.
type BudgetWarningService interface {
	// OnUsageChange is the repositories.BudgetUsageChangeHook of the usage write: it queues a
	// delivery to each of the budget's named channels for every threshold the change crossed.
	OnUsageChange(ctx context.Context, tx *gorm.DB, change repositories.BudgetUsageChange) error
	// OnUsageWritten is called after a usage write is stored, and at every flush. It first tries
	// again the warnings that could not be queued. When a warning was queued, it puts the jobs of the queued warnings on the event delivery queue; otherwise it does
	// nothing. Without an event bus it does nothing: the deliveries stay queued.
	OnUsageWritten(ctx context.Context)
}

type budgetWarningService struct {
	repo      repositories.BudgetWarningRepository
	eventRepo repositories.EventRepository
	bus       events.Bus
	orgHandle OrgHandleLookup
	logger    *slog.Logger
	now       func() time.Time

	// unsent is set when a usage write queued a warning that has no job on the queue yet.
	unsent atomic.Bool
	// queued is when this process put a delivery's job on the queue, by event and destination;
	// sweepMu guards it and keeps sweeps from overlapping.
	sweepMu sync.Mutex
	queued  map[string]time.Time
	// skipped holds the channels already logged as unusable, by budget, project and channel; mu
	// guards it.
	mu      sync.Mutex
	skipped map[string]struct{}
	// transact is inTransaction; a test replaces it. held are the usage changes whose warnings
	// could not be queued, guarded by heldMu.
	transact func(context.Context, *gorm.DB, func(*gorm.DB) error) error
	heldMu   sync.Mutex
	held     []repositories.BudgetUsageChange
}

// maxSkippedChannelLogKeys bounds skipped; when it is full the log starts over.
const maxSkippedChannelLogKeys = 1000

// maxHeldWarnings bounds the usage changes whose warnings are kept for another try.
const maxHeldWarnings = 1000

// inTransaction runs fn in a transaction: under a savepoint of tx, or in one of its own when tx
// is nil.
func inTransaction(ctx context.Context, tx *gorm.DB, fn func(*gorm.DB) error) error {
	if tx == nil {
		tx = db.DB(ctx)
	}
	return tx.Transaction(fn)
}

// NewBudgetWarningService creates a BudgetWarningService. bus may be nil (events off): warnings
// are still queued as deliveries, and sent once a replica with a bus runs.
func NewBudgetWarningService(
	repo repositories.BudgetWarningRepository,
	eventRepo repositories.EventRepository,
	bus events.Bus,
	orgHandle OrgHandleLookup,
	logger *slog.Logger,
) BudgetWarningService {
	if bus == nil {
		logger.Info("Budget warnings are queued but not sent by this process: events are off")
	}
	return &budgetWarningService{
		repo: repo, eventRepo: eventRepo, bus: bus, orgHandle: orgHandle,
		logger: logger.With("component", "budget-warnings"), now: time.Now,
		queued: map[string]time.Time{}, skipped: map[string]struct{}{}, transact: inTransaction,
	}
}

// NewBudgetUsageChangeHook gives the usage service the warning service's hook.
func NewBudgetUsageChangeHook(w BudgetWarningService) repositories.BudgetUsageChangeHook {
	return w.OnUsageChange
}

// NewBudgetUsageWrittenHook gives the usage service the warning service's hook for a stored write.
func NewBudgetUsageWrittenHook(w BudgetWarningService) BudgetUsageWrittenHook {
	return w.OnUsageWritten
}

// budgetCrossing is a threshold a write took the spend to or past: the percentage and its amount.
type budgetCrossing struct {
	percent int32
	at      *big.Rat
}

// budgetCrossings returns the thresholds of cfg whose amount is above before and at or below
// spent. A total is raised once from below a threshold to it, so one write crosses it; raising the
// limit gives new amounts, and an edit warns nothing by itself. It returns none for a budget
// without warnings, an inactive one, or one whose amount cannot be read.
func budgetCrossings(cfg *models.BudgetConfig, before, spent string) []budgetCrossing {
	w := cfg.Warnings
	if w == nil || cfg.Status != models.BudgetStatusActive {
		return nil
	}
	amount, ok := new(big.Rat).SetString(cfg.Limit.Amount)
	if !ok || amount.Sign() <= 0 {
		return nil
	}
	now, ok := new(big.Rat).SetString(spent)
	if !ok {
		return nil
	}
	was, ok := new(big.Rat).SetString(before)
	if !ok {
		was = new(big.Rat)
	}
	var out []budgetCrossing
	for _, t := range w.Thresholds {
		at := new(big.Rat).Mul(amount, big.NewRat(int64(t), 100))
		if was.Cmp(at) < 0 && at.Cmp(now) <= 0 {
			out = append(out, budgetCrossing{percent: t, at: at})
		}
	}
	return out
}

// OnUsageChange queues the warnings of a usage change under a savepoint of the usage write: when
// that fails, the write keeps the spend and the warning is queued again at a later flush.
func (s *budgetWarningService) OnUsageChange(ctx context.Context, tx *gorm.DB, change repositories.BudgetUsageChange) error {
	err := s.transact(ctx, tx, func(sp *gorm.DB) error { return s.queueWarnings(ctx, sp, change) })
	if err != nil {
		s.logger.Error("Failed to queue a budget warning: it is tried again",
			"budgetId", change.After.BudgetID, "orgId", change.After.OUID, "error", err)
		s.hold(change)
	}
	return nil
}

// hold keeps a change for another try, up to maxHeldWarnings; one already held is not kept twice.
func (s *budgetWarningService) hold(change repositories.BudgetUsageChange) {
	s.heldMu.Lock()
	full := false
	same := func(h repositories.BudgetUsageChange) bool {
		return h.Before == change.Before && h.After.Spent == change.After.Spent &&
			h.After.BudgetID == change.After.BudgetID && h.After.BudgetUsageID == change.After.BudgetUsageID &&
			h.After.PeriodStart.Equal(change.After.PeriodStart)
	}
	switch {
	case slices.ContainsFunc(s.held, same):
	case len(s.held) >= maxHeldWarnings:
		full = true
	default:
		s.held = append(s.held, change)
	}
	s.heldMu.Unlock()
	if full {
		s.logger.Error("Budget warning dropped: too many are waiting to be queued", "budgetId", change.After.BudgetID)
	}
}

// queueHeld tries again the warnings that could not be queued.
func (s *budgetWarningService) queueHeld(ctx context.Context) {
	s.heldMu.Lock()
	held := s.held
	s.held = nil
	s.heldMu.Unlock()
	var failure error
	failed := 0
	for _, change := range held {
		err := s.transact(ctx, nil, func(tx *gorm.DB) error { return s.queueWarnings(ctx, tx, change) })
		if err != nil {
			failure, failed = err, failed+1
			s.hold(change)
		}
	}
	if failed > 0 {
		s.logger.Error("Failed to queue budget warnings: they are tried again", "warnings", failed, "error", failure)
	}
}

// queueWarnings queues, in tx, a delivery to each of the budget's channels for every threshold
// the change crossed.
func (s *budgetWarningService) queueWarnings(ctx context.Context, tx *gorm.DB, change repositories.BudgetUsageChange) error {
	row := change.After
	b, err := s.repo.BudgetByID(ctx, tx, row.OUID, row.BudgetID)
	if errors.Is(err, utils.ErrBudgetNotFound) {
		return nil // deleted since it reported; its usage goes with it
	}
	if err != nil {
		return fmt.Errorf("failed to load the budget of a usage change: %w", err)
	}
	cfg := &b.Configuration
	crossings := budgetCrossings(cfg, change.Before, row.Spent)
	if len(crossings) == 0 || len(cfg.Warnings.Channels) == 0 {
		return nil
	}
	handle, err := s.orgHandle(ctx, row.OUID)
	if err != nil {
		// The handle only labels the message; the warning must not wait for it.
		s.logger.Warn("Could not read the organization handle of a budget warning", "orgId", row.OUID, "error", err)
		handle = ""
	}
	spent, ok := new(big.Rat).SetString(row.Spent)
	if !ok {
		return nil
	}
	project := row.Usage[models.BudgetTypeProject]
	if project == "" {
		project = models.BudgetProject(cfg)
	}
	for _, c := range crossings {
		e := budgetWarningEvent(b, row, c, spent, s.now())
		e.OrgHandle = handle
		queued, notUsable, err := s.repo.QueueDeliveries(ctx, tx, row.OUID, project, cfg.Warnings.Channels, e)
		if err != nil {
			return fmt.Errorf("failed to queue the warning of budget %s: %w", b.Name, err)
		}
		s.logSkippedChannels(b, project, notUsable)
		if queued == 0 {
			s.logger.Debug("No notification channel of the budget can receive its warning", "budget", b.Name, "orgId", row.OUID)
		} else {
			s.unsent.Store(true)
		}
	}
	return nil
}

// logSkippedChannels says, once per budget, project and channel, that a channel the budget names
// was skipped because it may not be used for the project (it was changed after the budget was
// saved); the warning still goes to the others.
func (s *budgetWarningService) logSkippedChannels(b *models.Budget, project string, names []string) {
	for _, name := range names {
		key := b.ID.String() + "/" + project + "/" + name
		s.mu.Lock()
		_, seen := s.skipped[key]
		if !seen {
			if len(s.skipped) >= maxSkippedChannelLogKeys {
				clear(s.skipped)
			}
			s.skipped[key] = struct{}{}
		}
		s.mu.Unlock()
		if !seen {
			s.logger.Warn("A notification channel of the budget is not available to its project; it gets no warning",
				"budget", b.Name, "project", project, "channel", name)
		}
	}
}

// budgetWarningEvent is the warning of one threshold crossed. Its ID is the budget, period, usage
// and threshold amount, so each reaches a channel once however often it is raised.
func budgetWarningEvent(b *models.Budget, row models.BudgetUsage, c budgetCrossing, spent *big.Rat, at time.Time) events.Event {
	period := row.PeriodStart.UTC()
	limit := b.Configuration.Limit
	displayName := b.Configuration.DisplayName
	if displayName == "" {
		displayName = b.Name
	}
	resets := budgetPeriodEnd(limit.Period, period)
	id := fmt.Sprintf("budget:%s:%s:%s:%s", b.ID, period.Format(time.DateOnly), row.BudgetUsageID, utils.CanonicalDecimal(c.at))
	e := events.New(id, events.TypeBudgetThresholdCrossed, events.ScopeOrg, row.OUID, "", "", at)
	e.Subject = b.Name
	usage := row.Usage
	if usage == nil {
		usage = map[string]string{}
	}
	e.Data = map[string]any{
		"budget":      b.Name,
		"displayName": displayName,
		"usage":       usage,
		"limit":       limit.Amount,
		"action":      limit.Action,
		"threshold":   c.percent,
		"spent":       spent.FloatString(2),
		"resetsAt":    resets.Format(time.RFC3339),
		"message":     budgetWarningMessage(displayName, usage, c.percent, spent, limit, resets),
	}
	return e
}

// budgetWarningMessage is the warning as people read it, one labelled fact per line: the budget,
// how far the threshold is, the spend against the limit, who it is for (unless the limit is
// shared), when it resets and what happens at the limit.
func budgetWarningMessage(name string, usage map[string]string, percent int32, spent *big.Rat,
	limit models.BudgetLimit, resets time.Time,
) string {
	period := map[string]string{
		models.BudgetPeriodDay: "daily", models.BudgetPeriodWeek: "weekly", models.BudgetPeriodMonth: "monthly",
	}[limit.Period]
	amount := limit.Amount
	if r, ok := new(big.Rat).SetString(limit.Amount); ok {
		amount = r.FloatString(2)
	}
	lines := []string{
		"Budget: " + name,
		fmt.Sprintf("Reached: %d%% of the %s limit", percent, period),
		fmt.Sprintf("Spent: $%s of $%s", spent.FloatString(2), amount),
	}
	if len(usage) > 0 {
		lines = append(lines, "For: "+budgetWarningUsageLabel(usage))
	}
	lines = append(lines, "Resets: "+resets.Format("2 Jan")+" (UTC)")
	switch {
	case limit.Action != models.BudgetActionBlock:
		lines = append(lines, "At the limit: alerts only, requests continue")
	case limit.BlockAt != nil && *limit.BlockAt < 100:
		lines = append(lines, fmt.Sprintf("At the limit: requests are blocked at %d%%", *limit.BlockAt))
	default:
		lines = append(lines, "At the limit: requests are blocked")
	}
	return strings.Join(lines, "\n")
}

// budgetWarningUsageLabel names a usage in a warning: its values ordered by type, the project left
// out when the agent is there (the agent names it).
func budgetWarningUsageLabel(values map[string]string) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		if k == models.BudgetTypeProject && values[models.BudgetTypeAgent] != "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = values[k]
	}
	return strings.Join(parts, ", ")
}

// budgetPeriodEnd is when a period starting at start resets: the UTC calendar day, week (from
// Monday) or month after it.
func budgetPeriodEnd(period string, start time.Time) time.Time {
	switch period {
	case models.BudgetPeriodDay:
		return start.AddDate(0, 0, 1)
	case models.BudgetPeriodWeek:
		return start.AddDate(0, 0, 7)
	default:
		return start.AddDate(0, 1, 0)
	}
}

func (s *budgetWarningService) OnUsageWritten(ctx context.Context) {
	s.queueHeld(ctx)
	if s.bus == nil || !s.unsent.Swap(false) {
		return
	}
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	if !s.sweep(ctx) {
		s.unsent.Store(true) // tried again with the next write
	}
}

// sweep puts the jobs of warnings no worker has tried yet on the delivery queue, and reports
// whether it got every one there. The queue keeps one job per event and destination for a while,
// and the dispatcher sends a delivery that is no longer pending at most once, so a job queued twice
// sends nothing twice. A warning whose job a crash lost is queued again by the next sweep, on any
// replica, until it is old enough to count as lost.
func (s *budgetWarningService) sweep(ctx context.Context) bool {
	now := s.now()
	for key, at := range s.queued {
		if now.Sub(at) > budgetWarningRemember {
			delete(s.queued, key)
		}
	}
	pending, err := s.eventRepo.UnsentDeliveries(ctx, events.TypeBudgetThresholdCrossed,
		now.Add(-eventDeliveryLostAfter), now, budgetWarningBatch)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Error("Failed to read queued budget warnings", "error", err)
		}
		return false
	}
	queuedAll := true
	for i := range pending {
		d := &pending[i]
		key := d.EventID + ":" + d.DestinationID.String()
		if _, done := s.queued[key]; done {
			continue
		}
		body, err := json.Marshal(eventDeliveryJob{DestinationID: d.DestinationID.String(), Event: d.Payload})
		if err != nil {
			s.logger.Error("Failed to encode a budget warning delivery", "eventId", d.EventID, "error", err)
			continue
		}
		if err := s.bus.Enqueue(ctx, events.QueueEventDeliveries, key, body); err != nil {
			s.logger.Warn("Failed to queue a budget warning delivery; will retry", "eventId", d.EventID, "error", err)
			queuedAll = false
			continue
		}
		s.queued[key] = now
	}
	return queuedAll
}
