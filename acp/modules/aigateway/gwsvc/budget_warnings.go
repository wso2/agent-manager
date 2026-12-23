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

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/acp/pkg/dberr"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"
)

// GatewayMessageBudgetUsage is the type of a gateway's usage message,
// dotted like deployment.ack.
const GatewayMessageBudgetUsage = "budget.usage"

// GatewayUsageMessage is a gateway's usage message: its budget usage totals.
type GatewayUsageMessage struct {
	Usages []GatewayUsageEntry `json:"usages"`
}

// GatewayUsageEntry is one usage's total in one period, across every gateway
// sharing the counter it was counted in. Source tells that counter apart from
// others counting the same usage (as for cost); a gateway that reports none is
// stored as gwmodels.BudgetUsageNoSource.
type GatewayUsageEntry struct {
	Budget           string            `json:"budget"`
	PeriodStart      string            `json:"periodStart"`
	UsageUUID        string            `json:"usageUuid"`
	Source           string            `json:"source"`
	Usage            map[string]string `json:"usage"`
	Spent            string            `json:"spent"`
	UnpricedRequests int64             `json:"unpricedRequests"`

	// gateway is the reporting gateway, set on receipt and never serialized.
	gateway string
}

// BudgetWarningService keeps the spend gateways report for each budget usage and
// raises a warning, once, for every threshold an usage crosses: the write that takes
// the spend from below a threshold to or past it sends the warning to the budget's
// notification channels through notifications/v1, queued in that write's transaction.
type BudgetWarningService struct {
	budgets  gwrepo.BudgetRepository
	usage    gwrepo.BudgetUsageRepository
	gateways gwrepo.GatewayRepository
	imports  gwrepo.GatewayImportRepository
	costs    CostRecorder
	// disabled is COST_MANAGEMENT_ENABLED false: nothing gateways report is kept.
	disabled bool
	// notifier sends warnings to channels; nil records spend without warnings.
	notifier notifyv1.Notifier

	// Reports are coalesced here, per organization, latest total per usage,
	// and written every flush interval, so the database load follows how many totals
	// changed, not how many reports, gateways or requests there were. A
	// gateway's connection never waits on the database. Before Start (tests), HandleUsage
	// records inline.
	mu       sync.Mutex
	pending  map[string]*pendingUsage
	ouOf     sync.Map // gateway UUID -> organization; a gateway never changes organization
	flush    time.Duration
	started  atomic.Bool
	stopCh   chan struct{}
	stopOnce sync.Once
	done     sync.WaitGroup

	// keptFrom is, per budget, the period before which this replica has already deleted
	// usages; a new period's first write deletes the past ones.
	periodMu sync.Mutex
	keptFrom map[uuid.UUID]time.Time

	// unsent are warnings that could not be queued, kept to be tried again with the next flushes;
	// an event's ID makes a repeat reach a channel once. A replica that stops first loses them.
	warnMu sync.Mutex
	unsent []notifyv1.Notification

	now func() time.Time
}

// maxUnsentWarnings bounds the warnings kept for another try.
const maxUnsentWarnings = 1000

// pendingUsage is one organization's totals waiting to be written: the highest total
// reported for each usage period.
type pendingUsage struct {
	usages map[usageEntryKey]GatewayUsageEntry
}

type usageEntryKey struct{ gateway, budget, usage, period, source string }

// defaultUsageFlush is the flush interval when the settings give none.
const defaultUsageFlush = 5 * time.Second

// NewBudgetWarningService creates a BudgetWarningService; settings give the flush interval.
func NewBudgetWarningService(
	budgets gwrepo.BudgetRepository,
	usage gwrepo.BudgetUsageRepository,
	gateways gwrepo.GatewayRepository,
	imports gwrepo.GatewayImportRepository,
	costs CostRecorder,
	notifier notifyv1.Notifier,
	settings gwconfig.Settings,
) *BudgetWarningService {
	flush := settings.BudgetUsageFlush
	if flush <= 0 {
		flush = defaultUsageFlush
	}
	return &BudgetWarningService{
		budgets: budgets, usage: usage, gateways: gateways, imports: imports, costs: costs, notifier: notifier, disabled: settings.CostManagementDisabled,
		pending: map[string]*pendingUsage{}, flush: flush, stopCh: make(chan struct{}),
		keptFrom: map[uuid.UUID]time.Time{}, now: time.Now,
	}
}

// publisher returns how a warning is sent, or nil when warnings are not sent.
func (s *BudgetWarningService) publisher() gwrepo.WarningPublisher {
	if s.notifier == nil {
		return nil
	}
	return func(ctx context.Context, tx *gorm.DB, n notifyv1.Notification) error {
		return s.notifier.Notify(ctx, tx, n)
	}
}

// Start writes the coalesced totals every flush interval until Stop, and once more then.
func (s *BudgetWarningService) Start(ctx context.Context) error {
	s.started.Store(true)
	s.done.Add(1)
	go func() {
		defer s.done.Done()
		ticker := time.NewTicker(s.flush)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				s.writeLast(ctx)
				return
			case <-s.stopCh:
				s.writeLast(ctx) // ctx may be canceled too: a shutdown cancels it, then stops
				return
			case <-ticker.C:
				s.writePending(ctx)
			}
		}
	}()
	return nil
}

// finalFlushTimeout bounds the flush on the way out. It is under the time the module host waits
// for a stopping worker (10 s), so that the rest of the module's shutdown still runs.
const finalFlushTimeout = 5 * time.Second

// writeLast is the flush on the way out, on a context that outlives ctx but not for ever: a
// stalled database must not hold up the shutdown.
func (s *BudgetWarningService) writeLast(ctx context.Context) {
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalFlushTimeout)
	defer cancel()
	s.writePending(final)
}

// Stop writes what is pending and stops. Totals a crashed replica never wrote reach
// another one: its gateways reconnect there and send every current total again.
func (s *BudgetWarningService) Stop() error {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.done.Wait()
	})
	return nil
}

// HandleUsage takes a gateway's usage message from its connection: coalesced into the
// pending totals once started (no database work). Before Start it records inline, so
// tests and callers without the writer loop still see the totals written.
func (s *BudgetWarningService) HandleUsage(ctx context.Context, gatewayID string, payload json.RawMessage) {
	if s.disabled {
		return
	}
	if !s.started.Load() {
		s.RecordUsage(ctx, gatewayID, payload)
		return
	}
	ouID, msg, log, ok := s.parseUsage(gatewayID, payload)
	if !ok {
		return
	}
	log.Debug("Budget usage received", "usages", len(msg.Usages))
	s.coalesce(ouID, msg)
}

// HandleCostReport takes a gateway's cost.report from its connection: its totals are held
// for the gateway's organization and written after the budget usage, every flush interval,
// so the connection never waits on the database. Before Start (tests) they are written
// inline.
func (s *BudgetWarningService) HandleCostReport(ctx context.Context, gatewayID string, payload json.RawMessage) {
	if s.costs == nil || s.disabled {
		return
	}
	ouID, ok := s.orgOf(gatewayID, slog.With("gatewayID", gatewayID))
	if !ok {
		return
	}
	s.costs.HoldCostReport(ouID, payload)
	if !s.started.Load() {
		s.costs.WriteCostTotals(ctx)
	}
}

// parseUsage reads a gateway's usage message and finds the gateway's organization;
// false when either fails (logged).
func (s *BudgetWarningService) parseUsage(gatewayID string, payload json.RawMessage) (string, GatewayUsageMessage, *slog.Logger, bool) {
	log := slog.With("gatewayID", gatewayID)
	var msg GatewayUsageMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		log.Error("Failed to parse budget usage", "error", err)
		return "", msg, log, false
	}
	for i := range msg.Usages {
		msg.Usages[i].gateway = gatewayID
	}
	ouID, ok := s.orgOf(gatewayID, log)
	return ouID, msg, log, ok
}

// coalesce merges totals into the organization's pending ones, keeping the higher.
func (s *BudgetWarningService) coalesce(ouID string, msg GatewayUsageMessage) {
	// Every entry is checked before the merge, so that an invalid one does not replace the
	// labels of a valid total still waiting to be written, and before the lock, which no log
	// call may hold.
	entries := make([]GatewayUsageEntry, 0, len(msg.Usages))
	for _, a := range msg.Usages {
		if err := checkUsageEntry(ouID, a); err != nil {
			warnLimited("usage:"+a.UsageUUID, "Invalid budget usage ignored",
				"usageUuid", a.UsageUUID, "reason", err.Error())
			continue
		}
		entries = append(entries, a)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending[ouID]
	if p == nil {
		p = &pendingUsage{usages: map[usageEntryKey]GatewayUsageEntry{}}
		s.pending[ouID] = p
	}
	for _, a := range entries {
		if a.Source == "" {
			a.Source = gwmodels.BudgetUsageNoSource
		}
		k := usageEntryKey{a.gateway, a.Budget, a.UsageUUID, a.PeriodStart, a.Source}
		if old, seen := p.usages[k]; seen {
			if !gwutil.DecimalGreater(a.Spent, old.Spent) {
				a.Spent = old.Spent
			}
			a.UnpricedRequests = max(a.UnpricedRequests, old.UnpricedRequests)
		}
		p.usages[k] = a
	}
}

// orgOf returns the organization of a gateway, read once and then kept.
func (s *BudgetWarningService) orgOf(gatewayID string, log *slog.Logger) (string, bool) {
	if ou, ok := s.ouOf.Load(gatewayID); ok {
		return ou.(string), true
	}
	gateway, err := s.gateways.GetByUUID(gatewayID)
	if err != nil || gateway == nil {
		log.Error("Failed to find the gateway of a budget usage report", "error", err)
		return "", false
	}
	s.ouOf.Store(gatewayID, gateway.OUID)
	return gateway.OUID, true
}

// writePending writes every organization's coalesced totals: one batch per table, and then
// the held cost totals.
func (s *BudgetWarningService) writePending(ctx context.Context) {
	s.sendHeldWarnings(ctx)
	s.mu.Lock()
	pending := s.pending
	s.pending = map[string]*pendingUsage{}
	s.mu.Unlock()
	for ouID, p := range pending {
		msg := GatewayUsageMessage{Usages: make([]GatewayUsageEntry, 0, len(p.usages))}
		for _, a := range p.usages {
			msg.Usages = append(msg.Usages, a)
		}
		started := time.Now()
		result := s.recordForOrg(ctx, ouID, msg, slog.With("orgId", ouID))
		if len(result.heldUsages) > 0 {
			s.coalesce(ouID, GatewayUsageMessage{Usages: result.heldUsages})
		}
		slog.Debug("Budget usage written", "orgId", ouID, "usages", len(msg.Usages), "took", time.Since(started))
	}
	if s.costs != nil {
		s.costs.WriteCostTotals(ctx)
	}
}

// RecordUsage parses a gateway's usage message and records it for the gateway's organization.
func (s *BudgetWarningService) RecordUsage(ctx context.Context, gatewayID string, payload json.RawMessage) {
	ouID, msg, log, ok := s.parseUsage(gatewayID, payload)
	if !ok {
		return
	}
	s.recordForOrg(ctx, ouID, msg, log)
}

// recordForOrg writes an organization's usages in one transaction;
// an usage with an unknown budget or invalid fields is skipped and logged.
func (s *BudgetWarningService) recordForOrg(ctx context.Context, ouID string, msg GatewayUsageMessage, log *slog.Logger) usageWriteResult {
	var err error
	var result usageWriteResult
	budgets := map[string]*gwmodels.Budget{}
	byID := map[uuid.UUID]*gwmodels.Budget{}
	cands := make([]usageCandidate, 0, len(msg.Usages))
	now := s.now()
	for _, a := range msg.Usages {
		if gwutil.HasUnstorableText(a.Budget) {
			// It names no budget, and the database would refuse even the lookup.
			warnLimited("usage:"+a.UsageUUID, "Invalid budget usage ignored",
				"usageUuid", a.UsageUUID, "reason", "budget has a NUL or invalid UTF-8")
			continue
		}
		b, ok := budgets[a.Budget]
		if !ok {
			b, err = s.budgets.Get(ctx, ouID, a.Budget)
			if errors.Is(err, gwerr.ErrBudgetNotFound) {
				b = nil
			} else if err != nil {
				log.Error("Failed to load a budget for its usage", "budget", a.Budget, "error", err)
				result.heldUsages = msg.Usages
				return result
			}
			budgets[a.Budget] = b
			if b != nil {
				byID[b.ID] = b
			}
		}
		if b == nil {
			log.Debug("Usage for an unknown budget ignored", "budget", a.Budget)
			continue
		}
		usage, err := usageRow(b, ouID, a)
		if err != nil {
			warnLimited("usage:"+a.Budget+":"+a.UsageUUID, "Invalid budget usage ignored",
				"budget", a.Budget, "usageUuid", a.UsageUUID, "reason", err.Error())
			continue
		}
		if !usagePeriodAllowed(b.Configuration.Limit.Period, usage.PeriodStart, now) {
			warnLimited("usage:"+a.Budget+":"+a.UsageUUID, "Invalid budget usage ignored",
				"budget", a.Budget, "usageUuid", a.UsageUUID, "reason", "periodStart is not a period of the budget")
			continue
		}
		cands = append(cands, usageCandidate{row: usage, gateway: a.gateway, budget: b})
	}
	rows, ok := s.countedUsages(ctx, ouID, cands, log)
	if !ok {
		result.heldUsages = msg.Usages
		return result
	}
	if !s.record(ctx, byID, rows, log) {
		result.heldUsages = msg.Usages
	}
	return result
}

// usageCandidate is a valid usage row with the gateway that reported it and its budget.
// refusalGrace is how long a refusal still drops a gateway's reports once it deleted the refused budget: reports it
// sent before may wait in any replica's buffer for a flush interval or more.
func (s *BudgetWarningService) refusalGrace() time.Duration {
	return max(time.Minute, 4*s.flush)
}

type usageCandidate struct {
	row     gwmodels.BudgetUsage
	gateway string
	budget  *gwmodels.Budget
}

type usageRowKey struct {
	budget, usage uuid.UUID
	period        time.Time
	source        string
}

// countedUsages keeps the rows from gateways that count for their budget: an imported
// budget's live copies, and any gateway not refused for a console budget's name (a cleared
// refusal counts for refusalGrace). The rest
// are dropped, and what remains is merged per usage, keeping the highest total, so gateways
// sharing a counter give one row. False when a lookup failed and the batch is to be held.
func (s *BudgetWarningService) countedUsages(ctx context.Context, ouID string, cands []usageCandidate,
	log *slog.Logger,
) ([]gwmodels.BudgetUsage, bool) {
	var importedIDs []uuid.UUID
	var names []string
	seen := map[uuid.UUID]bool{}
	for _, c := range cands {
		if seen[c.budget.ID] {
			continue
		}
		seen[c.budget.ID] = true
		if c.budget.Origin == gwmodels.BudgetOriginGateway {
			importedIDs = append(importedIDs, c.budget.ID)
		} else {
			names = append(names, c.budget.Name)
		}
	}
	var copies map[uuid.UUID][]gwmodels.ImportedBudgetCopy
	var refused map[string][]uuid.UUID
	var err error
	if len(importedIDs) > 0 {
		if copies, err = s.imports.BudgetCopies(ctx, nil, ouID, importedIDs); err != nil {
			log.Error("Failed to load the gateways holding budgets for their usage", "error", err)
			return nil, false
		}
	}
	if len(names) > 0 {
		if refused, err = s.imports.RefusedBudgetGateways(ctx, ouID, names, s.now().Add(-s.refusalGrace())); err != nil {
			log.Error("Failed to load the gateways refused for budgets for their usage", "error", err)
			return nil, false
		}
	}
	merged := map[usageRowKey]int{}
	rows := make([]gwmodels.BudgetUsage, 0, len(cands))
	dropped := 0
	for _, c := range cands {
		var counts bool
		if c.budget.Origin == gwmodels.BudgetOriginGateway {
			counts = slices.ContainsFunc(copies[c.budget.ID], func(cp gwmodels.ImportedBudgetCopy) bool {
				return cp.RemovedAt == nil && strings.EqualFold(cp.GatewayID.String(), c.gateway)
			})
		} else {
			counts = !slices.ContainsFunc(refused[c.budget.Name], func(g uuid.UUID) bool { return strings.EqualFold(g.String(), c.gateway) })
		}
		if !counts {
			dropped++
			continue
		}
		k := usageRowKey{c.row.BudgetID, c.row.BudgetUsageID, c.row.PeriodStart, c.row.Source}
		i, dup := merged[k]
		if !dup {
			merged[k] = len(rows)
			rows = append(rows, c.row)
			continue
		}
		if gwutil.DecimalGreater(c.row.Spent, rows[i].Spent) {
			rows[i].Spent = c.row.Spent
		}
		rows[i].UnpricedRequests = max(rows[i].UnpricedRequests, c.row.UnpricedRequests)
	}
	if dropped > 0 {
		log.Debug("Usage from gateways that do not hold the budget ignored", "usages", dropped)
	}
	return rows, true
}

// usageWriteResult says which of an organization's totals were not written; the caller
// keeps them for the next flush, since a quiet gateway may not report them again.
type usageWriteResult struct {
	heldUsages []GatewayUsageEntry
}

// checkUsageEntry reports why a gateway's usage entry could not be stored for any budget.
func checkUsageEntry(ouID string, a GatewayUsageEntry) error {
	if gwutil.HasUnstorableText(a.Budget) {
		return errors.New("budget has a NUL or invalid UTF-8")
	}
	_, err := usageRow(&gwmodels.Budget{}, ouID, a)
	return err
}

// usageRow validates one reported usage.
func usageRow(b *gwmodels.Budget, ouID string, a GatewayUsageEntry) (gwmodels.BudgetUsage, error) {
	budgetUsageID, err := uuid.Parse(a.UsageUUID)
	if err != nil {
		return gwmodels.BudgetUsage{}, errors.New("usageUuid is not a UUID")
	}
	periodStart, err := time.Parse(time.DateOnly, a.PeriodStart)
	if err != nil {
		return gwmodels.BudgetUsage{}, errors.New("periodStart is not a date")
	}
	if !gwutil.IsCanonicalAmount(a.Spent) {
		return gwmodels.BudgetUsage{}, errors.New(amountReason("spent", a.Spent))
	}
	if a.UnpricedRequests < 0 {
		return gwmodels.BudgetUsage{}, errors.New("unpricedRequests is negative")
	}
	// A source is optional: a gateway that reports none is stored as the source "-".
	source := a.Source
	if source == "" {
		source = gwmodels.BudgetUsageNoSource
	} else if err := checkCostSource(source); err != nil {
		return gwmodels.BudgetUsage{}, err
	}
	for k, v := range a.Usage {
		if gwutil.HasUnstorableText(k) || gwutil.HasUnstorableText(v) {
			return gwmodels.BudgetUsage{}, errors.New("usage has a NUL or invalid UTF-8")
		}
	}
	return gwmodels.BudgetUsage{
		BudgetID: b.ID, BudgetUsageID: budgetUsageID, OUID: ouID, Source: source,
		Usage: usageValues(a.Usage), PeriodStart: periodStart,
		Spent: a.Spent, UnpricedRequests: a.UnpricedRequests,
	}, nil
}

// usagePeriodTolerance is how far ahead of the server a gateway's clock may run: a period
// that starts within it is already the gateway's current one.
const usagePeriodTolerance = 10 * time.Minute

// usagePeriodAllowed reports whether start is a period start the budget has at now: the
// current period's, the one before it (a total reported late), or the next one when it
// starts within usagePeriodTolerance. The budget's own period gives the starts, as
// the budget's spend is read.
func usagePeriodAllowed(period string, start, now time.Time) bool {
	current := budgetPeriodStart(period, now)
	return start.Equal(current) ||
		start.Equal(budgetPeriodStart(period, current.Add(-time.Second))) ||
		start.Equal(budgetPeriodStart(period, now.Add(usagePeriodTolerance)))
}

// usageValues are the values an usage is separated by, as pages and warnings
// show them: an agent ("project/agent" on the gateway) is split into project and agent.
func usageValues(labels map[string]string) map[string]string {
	out := make(map[string]string, len(labels))
	for k, v := range labels {
		if k == budgetTypeAgent {
			if project, agent, ok := strings.Cut(v, "/"); ok {
				out[budgetTypeProject], out[budgetTypeAgent] = project, agent
				continue
			}
		}
		out[k] = v
	}
	return out
}

// record stores the usages' totals in one transaction and raises the warnings they
// cross, each in that transaction. A row the database rejects for its data is dropped
// and the others are written without it; false when some are still to be written.
func (s *BudgetWarningService) record(ctx context.Context, budgets map[uuid.UUID]*gwmodels.Budget,
	rows []gwmodels.BudgetUsage, log *slog.Logger,
) bool {
	if len(rows) == 0 {
		return true
	}
	publish := s.publisher()
	var warn gwrepo.WarnFunc
	if publish != nil {
		warn = func(before string, after gwmodels.BudgetUsage) []notifyv1.Notification {
			b := budgets[after.BudgetID]
			if b == nil {
				return nil
			}
			return budgetWarnings(b, before, after)
		}
	}
	var written []gwmodels.BudgetUsage
	var failure error
	left := writeIsolating(rows, func(batch []gwmodels.BudgetUsage) error {
		failure = s.usage.Record(ctx, batch, warn, publish)
		var unsent *gwrepo.WarningsNotSentError
		if errors.As(failure, &unsent) {
			// The spend is written; its warnings are tried again with the next flushes.
			log.Error("Failed to queue budget warnings", "warnings", len(unsent.Warnings), "error", unsent.Err)
			s.holdWarnings(unsent.Warnings, log)
			failure = nil
		}
		if failure != nil {
			return failure
		}
		written = append(written, batch...)
		return nil
	}, func(u gwmodels.BudgetUsage, err error) {
		// The row's key and the database's error code, never a value.
		log.Warn("Rejected budget usage dropped", "budgetId", u.BudgetID, "usageUuid", u.BudgetUsageID,
			"code", dberr.Code(err))
	})
	s.dropPastPeriods(ctx, written, log)
	if len(left) > 0 {
		log.Error("Failed to record budget usage", "usages", len(left), "error", failure)
		return false
	}
	return true
}

// holdWarnings keeps warnings that could not be queued, up to maxUnsentWarnings; one already
// held is not kept twice.
func (s *BudgetWarningService) holdWarnings(warnings []notifyv1.Notification, log *slog.Logger) {
	s.warnMu.Lock()
	dropped := 0
	for _, w := range warnings {
		switch {
		case slices.ContainsFunc(s.unsent, func(held notifyv1.Notification) bool { return held.ID == w.ID }):
		case len(s.unsent) >= maxUnsentWarnings:
			dropped++
		default:
			s.unsent = append(s.unsent, w)
		}
	}
	s.warnMu.Unlock()
	if dropped > 0 {
		log.Error("Budget warnings dropped: too many are waiting to be sent", "dropped", dropped)
	}
}

// sendHeldWarnings tries again the warnings that could not be queued.
func (s *BudgetWarningService) sendHeldWarnings(ctx context.Context) {
	publish := s.publisher()
	if publish == nil {
		return
	}
	s.warnMu.Lock()
	held := s.unsent
	s.unsent = nil
	s.warnMu.Unlock()
	var failed []notifyv1.Notification
	var failure error
	for _, w := range held {
		if err := publish(ctx, nil, w); err != nil {
			failed = append(failed, w)
			failure = err
		}
	}
	if len(failed) > 0 {
		slog.Error("Failed to queue budget warnings again", "warnings", len(failed), "error", failure)
		s.holdWarnings(failed, slog.Default())
	}
}

// writeIsolating writes rows with write. When a write fails for its data, the batch is halved until
// the rows the database rejects are alone: each of those is passed to drop and left out, and the
// rest is written. It returns the rows a transient error kept from being written.
func writeIsolating[T any](rows []T, write func([]T) error, drop func(T, error)) []T {
	if len(rows) == 0 {
		return nil
	}
	err := write(rows)
	switch {
	case err == nil:
		return nil
	case !dberr.IsInvalidData(err):
		return rows
	case len(rows) == 1:
		drop(rows[0], err)
		return nil
	}
	mid := len(rows) / 2
	left := writeIsolating(rows[:mid], write, drop)
	return append(left, writeIsolating(rows[mid:], write, drop)...)
}

// dropPastPeriods deletes, for each budget written, the usages of the
// periods before the latest one written, once per budget and period on this replica: a
// period's spend no longer counts once the next one starts. A failure is tried again with
// the budget's next write.
func (s *BudgetWarningService) dropPastPeriods(ctx context.Context, rows []gwmodels.BudgetUsage,
	log *slog.Logger,
) {
	latest := map[uuid.UUID]time.Time{}
	orgOf := map[uuid.UUID]string{}
	for _, r := range rows {
		if r.PeriodStart.After(latest[r.BudgetID]) {
			latest[r.BudgetID], orgOf[r.BudgetID] = r.PeriodStart, r.OUID
		}
	}
	for budgetID, start := range latest {
		s.periodMu.Lock()
		done := !start.After(s.keptFrom[budgetID])
		s.periodMu.Unlock()
		if done {
			continue
		}
		deleted, err := s.usage.DeletePeriodsBefore(ctx, orgOf[budgetID], budgetID, start)
		if err != nil {
			log.Error("Failed to delete a budget's past periods", "budgetId", budgetID, "error", err)
			continue
		}
		s.periodMu.Lock()
		if start.After(s.keptFrom[budgetID]) {
			s.keptFrom[budgetID] = start
		}
		s.periodMu.Unlock()
		if deleted > 0 {
			log.Info("Deleted a budget's past periods", "budgetId", budgetID, "usages", deleted)
		}
	}
}

// budgetWarnings returns a warning for every threshold a write crossed: its amount is
// above the total the usage held before the write and at or below the total after
// it. A threshold amount is crossed once per usage and period, as the total only
// rises; raising the limit gives new amounts, and an edit warns nothing by itself.
func budgetWarnings(b *gwmodels.Budget, before string, row gwmodels.BudgetUsage) []notifyv1.Notification {
	w := b.Configuration.Warnings
	if w == nil || b.Configuration.Status != budgetStatusActive {
		return nil
	}
	amount, ok := new(big.Rat).SetString(b.Configuration.Limit.Amount)
	if !ok || amount.Sign() <= 0 {
		return nil
	}
	spent, ok := new(big.Rat).SetString(row.Spent)
	if !ok {
		return nil
	}
	was, ok := new(big.Rat).SetString(before)
	if !ok {
		was = new(big.Rat)
	}
	var out []notifyv1.Notification
	for _, t := range w.Thresholds {
		at := new(big.Rat).Mul(amount, big.NewRat(int64(t), 100))
		if was.Cmp(at) >= 0 || spent.Cmp(at) < 0 {
			continue
		}
		out = append(out, warningNotice(b, row, int(t), at, spent))
	}
	return out
}

// BudgetWarningEvent is the type of a budget warning sent to its channels.
const BudgetWarningEvent = "ai-gateway.budget.threshold_crossed"

// warningNotice is the warning of one threshold crossed, for the budget's channels.
// Its ID is the budget, period, usage and threshold amount, so each reaches a
// channel once.
func warningNotice(b *gwmodels.Budget, row gwmodels.BudgetUsage, threshold int, at, spent *big.Rat) notifyv1.Notification {
	period := row.PeriodStart.UTC()
	project := row.Usage[budgetTypeProject]
	if project == "" {
		project = budgetProject(&b.Configuration)
	}
	agent := ""
	if project != "" {
		agent = row.Usage[budgetTypeAgent]
	}
	limit := b.Configuration.Limit
	resets := periodEnd(limit.Period, period)
	displayName := b.Configuration.DisplayName
	if displayName == "" {
		displayName = b.Name
	}
	var channels []string
	if w := b.Configuration.Warnings; w != nil {
		channels = w.Channels
	}
	return notifyv1.Notification{
		OrgID: b.OrgID, OrgName: b.OrgName, Channels: channels, Type: BudgetWarningEvent,
		// The threshold amount exactly: two of them can round to the same cent.
		ID:      fmt.Sprintf("budget:%s:%s:%s:%s", b.ID, period.Format(time.DateOnly), row.BudgetUsageID, gwutil.CanonicalDecimal(at)),
		Project: project, Agent: agent, Subject: b.Name,
		Data: map[string]any{
			"budget":      b.Name,
			"displayName": displayName,
			"usage":       row.Usage,
			"limit":       limit.Amount,
			"action":      limit.Action,
			"threshold":   threshold,
			"spent":       spent.FloatString(2),
			"resetsAt":    resets.Format(time.RFC3339),
			"message":     warningMessage(displayName, row.Usage, threshold, spent, limit, resets),
		},
	}
}

// warningMessage is the warning as people read it, one labelled fact per line: the
// budget, how far the threshold is, the spend against the limit, who it is for (unless
// the limit is shared), when it resets and what happens at the limit.
func warningMessage(name string, usage map[string]string, threshold int, spent *big.Rat,
	limit gwmodels.BudgetLimit, resets time.Time,
) string {
	period := map[string]string{"day": "daily", "week": "weekly", "month": "monthly"}[limit.Period]
	lines := []string{
		"Budget: " + name,
		fmt.Sprintf("Reached: %d%% of the %s limit", threshold, period),
		fmt.Sprintf("Spent: $%s of $%s", spent.FloatString(2), amountString(limit.Amount)),
	}
	if len(usage) > 0 {
		lines = append(lines, "For: "+usageLabel(usage))
	}
	lines = append(lines, "Resets: "+resets.Format("2 Jan")+" (UTC)")
	switch {
	case limit.Action != budgetActionBlock:
		lines = append(lines, "At the limit: alerts only, requests continue")
	case limit.BlockAt != nil && *limit.BlockAt < 100:
		lines = append(lines, fmt.Sprintf("At the limit: requests are blocked at %d%%", *limit.BlockAt))
	default:
		lines = append(lines, "At the limit: requests are blocked")
	}
	return strings.Join(lines, "\n")
}

// usageLabel names an usage in a warning: its values, or "Spend" when the
// budget is shared.
func usageLabel(values map[string]string) string {
	if len(values) == 0 {
		return "Spend"
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		if k == budgetTypeProject && values[budgetTypeAgent] != "" {
			continue // the agent names it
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

func amountString(amount string) string {
	if r, ok := new(big.Rat).SetString(amount); ok {
		return r.FloatString(2)
	}
	return amount
}

// periodEnd is when a budget period starting at start resets (UTC calendar; weeks
// start Monday).
func periodEnd(period string, start time.Time) time.Time {
	switch period {
	case "day":
		return start.AddDate(0, 0, 1)
	case "week":
		return start.AddDate(0, 0, 7)
	default:
		return start.AddDate(0, 1, 0)
	}
}
