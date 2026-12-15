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
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// costMonthsKept is how many months of cost totals are kept; the current month is one of them.
const costMonthsKept = 3

// Column limits of budget_usages and cost_usages (migrations 060 and 061).
const (
	maxAmountLen    = 32  // spent, cost: VARCHAR(32)
	maxProjectLen   = 63  // project, agent: VARCHAR(63)
	maxTextLen      = 255 // api_key, user_id, llm_provider, model: VARCHAR(255)
	maxUsageLabels  = 16  // label keys of one usage
	maxLabelKeyLen  = 63
	skippedLogEvery = 10 * time.Second
)

// defaultUsageFlush is the flush interval when the configuration gives none.
const defaultUsageFlush = 5 * time.Second

// GatewayMessageHandler handles one type of message a gateway sends over its websocket
// connection. gatewayID is the gateway the connection was authenticated as.
type GatewayMessageHandler interface {
	HandleGatewayMessage(ctx context.Context, gatewayID string, payload json.RawMessage)
}

// BudgetUsageService keeps the spend totals gateways report. Gateways report running totals,
// event-driven and in full when they connect. Spend totals are shared by every gateway on one spend
// tracker. A report is never added to another report of the same key: the control plane keeps the
// higher total, so a repeated, late or lower report changes nothing. (Cost totals are kept the same
// way for each source and then added up, see CostReportService.) The totals are held in memory per
// organization and written every flush
// interval, so the database load follows how many totals changed, not how many reports, gateways
// or requests there were, and a gateway's connection never waits on the database.
type BudgetUsageService interface {
	GatewayMessageHandler
	// Start writes the held totals every flush interval until ctx ends or Stop is called.
	Start(ctx context.Context) error
	// Stop writes what is held and stops.
	Stop() error
}

type budgetUsageService struct {
	budgetRepo repositories.BudgetRepository
	usageRepo  repositories.BudgetUsageRepository
	// onChange runs in the transaction of a usage write for every row it changed; nil does nothing.
	onChange repositories.BudgetUsageChangeHook
	// onWritten runs once a usage write is stored; nil does nothing.
	onWritten BudgetUsageWrittenHook
	flush     time.Duration
	now       func() time.Time

	mu      sync.Mutex
	pending map[string]*pendingUsage // by organization ID
	orgs    gatewayOrgs

	started  atomic.Bool
	stopCh   chan struct{}
	stopOnce sync.Once
	done     sync.WaitGroup

	// keptFrom is, per budget, the period start before which this process has already deleted
	// usages: the first write of a new period deletes what no longer counts, not a schedule.
	retentionMu sync.Mutex
	keptFrom    map[uuid.UUID]time.Time

	// skipLog limits the log lines about rows that are skipped or dropped: a gateway that keeps
	// sending the same bad row must not fill the log.
	skipLog logLimiter
}

// logLimiter lets one line through per interval and counts what it held back.
type logLimiter struct {
	mu         sync.Mutex
	last       time.Time
	suppressed int
}

// allow reports whether a line may be logged now and how many were held back since the last one.
func (l *logLimiter) allow(now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.last.IsZero() && now.Sub(l.last) < skippedLogEvery {
		l.suppressed++
		return false, 0
	}
	n := l.suppressed
	l.last, l.suppressed = now, 0
	return true, n
}

// logSkipped logs a skipped or dropped row, at most once per interval. It never logs a value, only
// the row key and the reason.
func (s *budgetUsageService) logSkipped(log *slog.Logger, msg string, args ...any) {
	if ok, held := s.skipLog.allow(s.now()); ok {
		log.Warn(msg, append(args, "similarSuppressed", held)...)
	}
}

// pendingUsage is one organization's totals waiting to be written: the highest reported for each
// usage period.
type pendingUsage struct {
	usages map[usageKey]pendingBudgetUsage
}

type usageKey struct {
	budget string
	usage  uuid.UUID
	period time.Time
	source string
}

// pendingBudgetUsage is a validated reported total; the row's BudgetID is set when the budget
// named by budget is looked up at the write.
type pendingBudgetUsage struct {
	budget string
	row    models.BudgetUsage
}

// BudgetUsageWrittenHook runs after a usage write is stored: the warning service sends the warnings
// the write queued.
type BudgetUsageWrittenHook func(ctx context.Context)

// NewBudgetUsageService creates a BudgetUsageService that writes every flush (a value of 0 or less
// is 5 seconds). onChange and onWritten are the seams of the warning service: onChange runs, in the
// transaction of a usage write, for each row the write changed; onWritten runs once a write is
// stored. Either may be nil, which does nothing.
func NewBudgetUsageService(
	budgetRepo repositories.BudgetRepository,
	usageRepo repositories.BudgetUsageRepository,
	gatewayRepo repositories.GatewayRepository,
	onChange repositories.BudgetUsageChangeHook,
	onWritten BudgetUsageWrittenHook,
	flush time.Duration,
) BudgetUsageService {
	if flush <= 0 {
		flush = defaultUsageFlush
	}
	return &budgetUsageService{
		budgetRepo: budgetRepo, usageRepo: usageRepo,
		orgs: gatewayOrgs{repo: gatewayRepo}, onChange: onChange, onWritten: onWritten, flush: flush, now: time.Now,
		pending: map[string]*pendingUsage{}, stopCh: make(chan struct{}),
		keptFrom: map[uuid.UUID]time.Time{},
	}
}

// NewConfiguredBudgetUsageService reads the flush interval from cfg.
func NewConfiguredBudgetUsageService(
	budgetRepo repositories.BudgetRepository,
	usageRepo repositories.BudgetUsageRepository,
	gatewayRepo repositories.GatewayRepository,
	onChange repositories.BudgetUsageChangeHook,
	onWritten BudgetUsageWrittenHook,
	cfg *config.Config,
) BudgetUsageService {
	return NewBudgetUsageService(budgetRepo, usageRepo, gatewayRepo, onChange, onWritten,
		time.Duration(cfg.BudgetUsageFlushSeconds)*time.Second)
}

// finalFlushTimeout bounds the write at shutdown, so a stalled database does not hold the exit.
const finalFlushTimeout = 5 * time.Second

// writeLast writes what is still pending when the service stops.
func (s *budgetUsageService) writeLast(ctx context.Context) {
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalFlushTimeout)
	defer cancel()
	s.writePending(final)
}

func (s *budgetUsageService) Start(ctx context.Context) error {
	s.started.Store(true)
	s.done.Add(1)
	slog.Info("Budget usage writer started", "flushInterval", s.flush)
	go func() {
		defer s.done.Done()
		defer slog.Info("Budget usage writer stopped")
		ticker := time.NewTicker(s.flush)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				s.writeLast(ctx)
				return
			case <-s.stopCh:
				s.writeLast(ctx)
				return
			case <-ticker.C:
				s.writePending(ctx)
			}
		}
	}()
	return nil
}

// Stop writes what is held and stops. Totals a crashed process never wrote reach another one: its
// gateways reconnect there and send every total again.
func (s *budgetUsageService) Stop() error {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.done.Wait()
	})
	return nil
}

// HandleGatewayMessage takes a gateway's budget.usage payload: held until the next flush once
// started, which does no database work. Before Start it writes inline, so a caller without the
// flush worker (a test) still sees the totals written.
func (s *budgetUsageService) HandleGatewayMessage(ctx context.Context, gatewayID string, payload json.RawMessage) {
	// Budgets and AI costs are off (COST_MANAGEMENT_ENABLED): nothing a gateway reports is kept.
	if config.GetConfig().CostManagementDisabled {
		return
	}
	log := slog.With("gatewayID", utils.SanitizeForLog(gatewayID))
	var msg models.BudgetUsageMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		log.Error("Failed to parse budget usage", "error", utils.SanitizeForLog(err.Error()))
		return
	}
	// The organization is the gateway's, never what the message says.
	ouID, ok := s.orgs.of(gatewayID, log)
	if !ok {
		return
	}
	held := s.validate(ouID, msg, log)
	if !s.started.Load() {
		s.write(ctx, ouID, held, log)
		return
	}
	log.Debug("Budget usage received", "usages", len(held.usages))
	s.coalesce(ouID, held)
}

// gatewayOrgs finds the organization of a gateway, read once and then kept: a gateway never
// changes organization.
type gatewayOrgs struct {
	repo repositories.GatewayRepository
	ouOf sync.Map
}

// of returns the organization of a gateway; false (logged) when it cannot be read.
func (g *gatewayOrgs) of(gatewayID string, log *slog.Logger) (string, bool) {
	if ou, ok := g.ouOf.Load(gatewayID); ok {
		return ou.(string), true
	}
	gateway, err := g.repo.GetByUUID(gatewayID)
	if err != nil {
		log.Error("Failed to find the gateway of a report", "error", utils.SanitizeForLog(err.Error()))
		return "", false
	}
	g.ouOf.Store(gatewayID, gateway.OUID)
	return gateway.OUID, true
}

// validate keeps the rows of a message that are valid; the others are skipped and logged, and the
// rest is still applied.
func (s *budgetUsageService) validate(ouID string, msg models.BudgetUsageMessage, log *slog.Logger) *pendingUsage {
	held := &pendingUsage{usages: map[usageKey]pendingBudgetUsage{}}
	for _, a := range msg.Usages {
		row, err := usageRow(ouID, a)
		if err != nil {
			s.logSkipped(log, "Invalid budget usage ignored", "budget", keyForLog(a.Budget), "reason", err.Error())
			continue
		}
		mergeUsage(held.usages, usageKey{a.Budget, row.BudgetUsageID, row.PeriodStart, row.Source}, pendingBudgetUsage{budget: a.Budget, row: row})
	}
	return held
}

// usageRow validates one reported usage total.
//
// Every value is checked against its column, so that no row can fail the write of the others. Errors
// name the field and a length, never the value.
func usageRow(ouID string, a models.ReportedBudgetUsage) (models.BudgetUsage, error) {
	if err := checkText("budget", a.Budget, maxTextLen, true); err != nil {
		return models.BudgetUsage{}, err
	}
	usageID, err := uuid.Parse(a.UsageUUID)
	if err != nil {
		return models.BudgetUsage{}, errors.New("usageUuid: not a UUID")
	}
	periodStart, err := time.Parse(time.DateOnly, a.PeriodStart)
	if err != nil {
		return models.BudgetUsage{}, errors.New("periodStart: not a date")
	}
	if err := checkAmount(a.Spent, a.UnpricedRequests); err != nil {
		return models.BudgetUsage{}, fmt.Errorf("spent: %w", err)
	}
	// A source is optional: a gateway that does not report one is stored as the source "-".
	source := a.Source
	if source == "" {
		source = models.BudgetUsageNoSource
	} else if err := checkCostSource(source); err != nil {
		return models.BudgetUsage{}, err
	}
	usage, err := usageValues(a.Usage)
	if err != nil {
		return models.BudgetUsage{}, err
	}
	return models.BudgetUsage{
		BudgetUsageID: usageID, OUID: ouID, Source: source, Usage: usage, PeriodStart: periodStart.UTC(),
		Spent: a.Spent, UnpricedRequests: a.UnpricedRequests,
	}, nil
}

// canonicalAmount is the only form of an amount a gateway reports: a non-negative decimal without
// sign, exponent, padding, a trailing zero or a bare point, with at most 12 decimals. The gateway
// formats with strconv.FormatFloat(v, 'f', -1, 64) rounded to 6 decimals, so real data always matches.
var canonicalAmount = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]{0,11}[1-9])?$`)

// checkAmount checks an amount is a canonical non-negative decimal of at most 32 characters (its
// VARCHAR(32) column) and a count of 0 or more (an int64 is within BIGINT). The error names the
// reason and a length, never the value.
func checkAmount(amount string, count int64) error {
	if len(amount) > maxAmountLen {
		return fmt.Errorf("amount is %d characters, at most %d", len(amount), maxAmountLen)
	}
	if !canonicalAmount.MatchString(amount) {
		return errors.New("amount is not a canonical non-negative decimal")
	}
	if count < 0 {
		return errors.New("count is negative")
	}
	return nil
}

// checkText checks a text that is stored: valid UTF-8, no NUL (PostgreSQL rejects both), and at
// most max bytes (a VARCHAR(n) counts characters, so bytes are a safe bound). The error names the
// field and a length only.
func checkText(field, v string, max int, required bool) error {
	switch {
	case required && strings.TrimSpace(v) == "":
		return fmt.Errorf("%s is empty", field)
	case len(v) > max:
		return fmt.Errorf("%s is %d bytes, at most %d", field, len(v), max)
	case utils.HasUnstorableText(v):
		return fmt.Errorf("%s has a NUL or invalid UTF-8", field)
	}
	return nil
}

// keyForLog bounds a row key from a report for the log.
// usagePeriodTolerance is how far ahead of the server a gateway's clock may run: a period
// that starts within it is already the gateway's current one.
const usagePeriodTolerance = 10 * time.Minute

// usagePeriodAllowed reports whether start is a period start the budget has at now: the
// current period's, the one before it (a total reported late), or the next one when it
// starts within usagePeriodTolerance. The budget's own period gives the starts.
func usagePeriodAllowed(period string, start, now time.Time) bool {
	current := budgetPeriodStart(period, now)
	return start.Equal(current) ||
		start.Equal(budgetPeriodStart(period, current.Add(-time.Second))) ||
		start.Equal(budgetPeriodStart(period, now.Add(usagePeriodTolerance)))
}

func keyForLog(s string) string { return utils.TruncateForLog(utils.SanitizeForLog(s), 64) }

// usageValues are what a usage is separated by, as pages and warnings show it: an agent, which a
// gateway reports as "project/agent", is split into project and agent.
func usageValues(labels map[string]string) (map[string]string, error) {
	if len(labels) > maxUsageLabels {
		return nil, fmt.Errorf("usage has %d labels, at most %d", len(labels), maxUsageLabels)
	}
	out := make(map[string]string, len(labels))
	for k, v := range labels {
		if err := checkText("usage label name", k, maxLabelKeyLen, true); err != nil {
			return nil, err
		}
		if k == models.BudgetTypeAgent {
			if project, agent, ok := strings.Cut(v, "/"); ok {
				if err := checkText("usage project", project, maxProjectLen, false); err != nil {
					return nil, err
				}
				if err := checkText("usage agent", agent, maxProjectLen, false); err != nil {
					return nil, err
				}
				out[models.BudgetTypeProject], out[models.BudgetTypeAgent] = project, agent
				continue
			}
		}
		limit := maxTextLen
		if k == models.BudgetTypeAgent || k == models.BudgetTypeProject {
			limit = maxProjectLen
		}
		if err := checkText("usage label "+k, v, limit, false); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

// decimalGreater reports whether a is above b; both are valid decimals.
func decimalGreater(a, b string) bool {
	x, okA := new(big.Rat).SetString(a)
	y, okB := new(big.Rat).SetString(b)
	return okA && okB && x.Cmp(y) > 0
}

// mergeUsage puts a total into m, keeping the higher spent and the higher unpriced count when the
// key is there already.
func mergeUsage(m map[usageKey]pendingBudgetUsage, k usageKey, v pendingBudgetUsage) {
	if old, seen := m[k]; seen {
		if !decimalGreater(v.row.Spent, old.row.Spent) {
			v.row.Spent = old.row.Spent
		}
		v.row.UnpricedRequests = max(v.row.UnpricedRequests, old.row.UnpricedRequests)
	}
	m[k] = v
}

// coalesce merges totals into the organization's held ones, keeping the higher.
func (s *budgetUsageService) coalesce(ouID string, in *pendingUsage) {
	if len(in.usages) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending[ouID]
	if p == nil {
		p = &pendingUsage{usages: map[usageKey]pendingBudgetUsage{}}
		s.pending[ouID] = p
	}
	for k, v := range in.usages {
		mergeUsage(p.usages, k, v)
	}
}

// writePending writes every organization's held totals.
func (s *budgetUsageService) writePending(ctx context.Context) {
	// Every flush, also one with nothing to write: a warning still waiting to be queued gets its turn.
	if s.onWritten != nil {
		s.onWritten(ctx)
	}
	s.mu.Lock()
	pending := s.pending
	s.pending = map[string]*pendingUsage{}
	s.mu.Unlock()
	for ouID, p := range pending {
		started := time.Now()
		s.write(ctx, ouID, p, slog.With("orgId", ouID))
		slog.Debug("Budget usage written", "orgId", ouID, "usages", len(p.usages), "took", time.Since(started))
	}
}

// write stores an organization's usage totals. What could
// not be written because the database could not be reached or was busy is held again for the next
// flush: a quiet gateway may not report it again. A row the database rejects for its data is
// dropped and logged, and does not hold back the others.
func (s *budgetUsageService) write(ctx context.Context, ouID string, p *pendingUsage, log *slog.Logger) {
	if len(p.usages) > 0 {
		if left := s.writeUsages(ctx, ouID, p.usages, log); len(left) > 0 {
			s.coalesce(ouID, &pendingUsage{usages: left})
		}
	}
}

// isDataError reports whether the database rejected the data of a statement (class 22, data
// exception: value too long, invalid text; class 23, integrity constraint), which a retry never
// fixes. Any other error, a connection or a busy database, is transient.
func isDataError(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || len(pgErr.Code) < 2 {
		return false
	}
	return pgErr.Code[:2] == "22" || pgErr.Code[:2] == "23"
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
	case !isDataError(err):
		return rows
	case len(rows) == 1:
		drop(rows[0], err)
		return nil
	}
	mid := len(rows) / 2
	left := writeIsolating(rows[:mid], write, drop)
	return append(left, writeIsolating(rows[mid:], write, drop)...)
}

// dropped logs a row the database rejected and that is left out; the log has the row key and the
// database's error code, never a value.
func (s *budgetUsageService) dropped(log *slog.Logger, what, key string, err error) {
	code := ""
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		code = pgErr.Code
	}
	s.logSkipped(log, "Rejected "+what+" dropped", "key", key, "sqlState", code)
}

// writeUsages writes the usage totals and returns those held for the next flush.
func (s *budgetUsageService) writeUsages(ctx context.Context, ouID string, usages map[usageKey]pendingBudgetUsage, log *slog.Logger) map[usageKey]pendingBudgetUsage {
	budgets := map[string]*models.Budget{}
	items := make([]pendingBudgetUsage, 0, len(usages))
	now := s.now()
	for _, u := range usages {
		b, seen := budgets[u.budget]
		if !seen {
			var err error
			b, err = s.budgetRepo.Get(ctx, ouID, u.budget)
			if errors.Is(err, utils.ErrBudgetNotFound) {
				b = nil
			} else if err != nil {
				log.Error("Failed to load a budget for its usage", "budget", keyForLog(u.budget), "error", err)
				return usages
			}
			budgets[u.budget] = b
		}
		if b == nil {
			log.Debug("Usage for an unknown budget ignored", "budget", keyForLog(u.budget))
			continue
		}
		if !usagePeriodAllowed(b.Configuration.Limit.Period, u.row.PeriodStart, now) {
			s.logSkipped(log, "Invalid budget usage ignored",
				"budget", keyForLog(u.budget), "reason", "periodStart is not a period of the budget")
			continue
		}
		u.row.BudgetID = b.ID
		items = append(items, u)
	}
	if len(items) == 0 {
		return nil
	}
	var written []models.BudgetUsage
	record := func(batch []pendingBudgetUsage) error {
		rows := make([]models.BudgetUsage, len(batch))
		for i, u := range batch {
			rows[i] = u.row
		}
		if err := s.usageRepo.Record(ctx, rows, s.onChange); err != nil {
			return err
		}
		written = append(written, rows...)
		return nil
	}
	left := writeIsolating(items, record, func(u pendingBudgetUsage, err error) {
		s.dropped(log, "budget usage", keyForLog(u.budget)+"/"+u.row.BudgetUsageID.String(), err)
	})
	if len(written) > 0 && s.onWritten != nil {
		s.onWritten(ctx)
	}
	s.dropPastPeriods(ctx, written, log)
	if len(left) > 0 {
		log.Error("Failed to record budget usage", "usages", len(left))
		held := make(map[usageKey]pendingBudgetUsage, len(left))
		for _, u := range left {
			held[usageKey{u.budget, u.row.BudgetUsageID, u.row.PeriodStart, u.row.Source}] = u
		}
		return held
	}
	return nil
}

// dropPastPeriods deletes, for each budget written, the rows of periods before the latest one
// written, once per budget and period on this process: a period's spend no longer counts once the
// next one starts. A failure is tried again with the budget's next write.
func (s *budgetUsageService) dropPastPeriods(ctx context.Context, rows []models.BudgetUsage, log *slog.Logger) {
	latest := map[uuid.UUID]time.Time{}
	orgOf := map[uuid.UUID]string{}
	for _, r := range rows {
		if r.PeriodStart.After(latest[r.BudgetID]) {
			latest[r.BudgetID], orgOf[r.BudgetID] = r.PeriodStart, r.OUID
		}
	}
	for budgetID, start := range latest {
		s.retentionMu.Lock()
		done := !start.After(s.keptFrom[budgetID])
		s.retentionMu.Unlock()
		if done {
			continue
		}
		deleted, err := s.usageRepo.DeletePeriodsBefore(ctx, orgOf[budgetID], budgetID, start)
		if err != nil {
			log.Error("Failed to delete a budget's past periods", "budgetId", budgetID, "error", err)
			continue
		}
		s.retentionMu.Lock()
		if start.After(s.keptFrom[budgetID]) {
			s.keptFrom[budgetID] = start
		}
		s.retentionMu.Unlock()
		if deleted > 0 {
			log.Info("Deleted a budget's past periods", "budgetId", budgetID, "usages", deleted)
		}
	}
}
