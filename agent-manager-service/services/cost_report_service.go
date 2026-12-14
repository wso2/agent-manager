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
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// costWriteTimeout bounds one write of an organization's cost totals.
const costWriteTimeout = 30 * time.Second

// CostReportService keeps the cost totals gateways report (cost.report). A row is the running
// total one source counted for one combination of values in one month. As BudgetUsageService does
// with spend, the control plane keeps the higher total of each source, so a repeated, late or
// lower row changes nothing and nothing is acknowledged; what a combination cost is the sum over
// its sources. Gateways send what changed, and all their totals when they connect. The totals are
// held in memory per organization and written every flush interval, so a gateway's connection
// never waits on the database, and what the database could not take is written later.
type CostReportService interface {
	GatewayMessageHandler
	// Start writes the held totals every flush interval until ctx ends or Stop is called.
	Start(ctx context.Context) error
	// Stop writes what is held and stops.
	Stop() error
}

// costRowID names one source's total for one combination of values in one month.
type costRowID struct {
	month  time.Time
	key    uuid.UUID
	source string
}

// heldCosts are an organization's totals waiting to be written: the highest reported for each.
type heldCosts map[costRowID]models.CostUsage

type costReportService struct {
	repo  repositories.CostUsageRepository
	orgs  gatewayOrgs
	flush time.Duration
	now   func() time.Time

	mu      sync.Mutex
	pending map[string]heldCosts // by organization ID

	started  atomic.Bool
	stopCh   chan struct{}
	stopOnce sync.Once
	done     sync.WaitGroup

	// sweptFrom is the first kept month every organization's older months were last deleted before:
	// the flush does it once per new first month.
	retentionMu sync.Mutex
	sweptFrom   time.Time

	// skipLog limits the log lines about rows that are skipped or dropped: a gateway that keeps
	// sending the same bad row must not fill the log.
	skipLog logLimiter
}

// NewCostReportService creates a CostReportService that writes every flush (a value of 0 or less
// is 10 seconds).
func NewCostReportService(repo repositories.CostUsageRepository, gatewayRepo repositories.GatewayRepository, flush time.Duration) CostReportService {
	if flush <= 0 {
		flush = defaultUsageFlush
	}
	return &costReportService{
		repo: repo, orgs: gatewayOrgs{repo: gatewayRepo}, flush: flush, now: time.Now,
		pending: map[string]heldCosts{}, stopCh: make(chan struct{}),
	}
}

// NewConfiguredCostReportService reads the flush interval from cfg: the one of budget usage.
func NewConfiguredCostReportService(repo repositories.CostUsageRepository, gatewayRepo repositories.GatewayRepository, cfg *config.Config) CostReportService {
	return NewCostReportService(repo, gatewayRepo, time.Duration(cfg.BudgetUsageFlushSeconds)*time.Second)
}

// writeLast writes what is still pending when the service stops.
func (s *costReportService) writeLast(ctx context.Context) {
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalFlushTimeout)
	defer cancel()
	s.writePending(final)
}

func (s *costReportService) Start(ctx context.Context) error {
	s.started.Store(true)
	s.done.Add(1)
	slog.Info("Cost usage writer started", "flushInterval", s.flush)
	go func() {
		defer s.done.Done()
		defer slog.Info("Cost usage writer stopped")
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
func (s *costReportService) Stop() error {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.done.Wait()
	})
	return nil
}

func (s *costReportService) logSkipped(log *slog.Logger, msg string, args ...any) {
	if ok, held := s.skipLog.allow(s.now()); ok {
		log.Warn(msg, append(args, "similarSuppressed", held)...)
	}
}

// HandleGatewayMessage takes a gateway's cost.report payload: held until the next flush once
// started. Before Start it writes inline, so a caller without the flush worker (a test) still sees
// the totals written.
func (s *costReportService) HandleGatewayMessage(ctx context.Context, gatewayID string, payload json.RawMessage) {
	// Budgets and AI costs are off (COST_MANAGEMENT_ENABLED): nothing a gateway reports is kept.
	if config.GetConfig().CostManagementDisabled {
		return
	}
	log := slog.With("gatewayID", utils.SanitizeForLog(gatewayID))
	var msg models.CostReportMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		log.Error("Failed to parse a cost report", "error", utils.SanitizeForLog(err.Error()))
		return
	}
	if len(msg.Rows) > models.MaxCostReportRows {
		s.logSkipped(log, "Cost report ignored",
			"reason", fmt.Sprintf("it has %d rows, at most %d", len(msg.Rows), models.MaxCostReportRows))
		return
	}
	// The organization is the gateway's, never what the message says.
	ouID, ok := s.orgs.of(gatewayID, log)
	if !ok {
		return
	}
	held := s.validate(ouID, msg.Rows, log)
	if !s.started.Load() {
		s.write(ctx, ouID, held, log)
		return
	}
	log.Debug("Cost report received", "rows", len(held))
	s.coalesce(ouID, held)
}

// validate keeps the rows of a message that are valid; the others are skipped and logged, and the
// rest is still applied.
func (s *costReportService) validate(ouID string, raw []json.RawMessage, log *slog.Logger) heldCosts {
	first := costFirstMonth(s.now())
	held := heldCosts{}
	for _, r := range raw {
		var c models.ReportedCostUsage
		if err := json.Unmarshal(r, &c); err != nil {
			s.logSkipped(log, "Invalid cost usage ignored", "reason", "the row is not a cost row")
			continue
		}
		row, err := costRow(ouID, c)
		if err != nil {
			s.logSkipped(log, "Invalid cost usage ignored", "costKey", keyForLog(c.CostKey), "reason", err.Error())
			continue
		}
		if row.Month.Before(first) {
			continue // older than the kept months
		}
		mergeCost(held, row)
	}
	return held
}

// mergeCost puts a total into m, keeping the higher cost and the higher counts when its row is
// there already.
func mergeCost(m heldCosts, row models.CostUsage) {
	id := costRowID{row.Month, row.CostKey, row.Source}
	if old, seen := m[id]; seen {
		if !decimalGreater(row.Cost, old.Cost) {
			row.Cost = old.Cost
		}
		row.MissingPriceRequests = max(row.MissingPriceRequests, old.MissingPriceRequests)
		row.UsageUnavailableRequests = max(row.UsageUnavailableRequests, old.UsageUnavailableRequests)
	}
	m[id] = row
}

// coalesce merges totals into the organization's held ones, keeping the higher.
func (s *costReportService) coalesce(ouID string, in heldCosts) {
	if len(in) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending[ouID]
	if p == nil {
		p = heldCosts{}
		s.pending[ouID] = p
	}
	for _, row := range in {
		mergeCost(p, row)
	}
}

// writePending writes every organization's held totals.
func (s *costReportService) writePending(ctx context.Context) {
	s.mu.Lock()
	pending := s.pending
	s.pending = map[string]heldCosts{}
	s.mu.Unlock()
	for ouID, held := range pending {
		s.write(ctx, ouID, held, slog.With("orgId", ouID))
	}
	s.dropOldMonthsOfAllOrgs(ctx, costFirstMonth(s.now()))
}

// write stores an organization's cost totals. What could not be written because the database
// could not be reached or was busy is held again for the next flush: a quiet gateway may not
// report it again. A row the database rejects for its data is dropped and logged, and does not
// hold back the others.
func (s *costReportService) write(ctx context.Context, ouID string, held heldCosts, log *slog.Logger) {
	if len(held) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, costWriteTimeout)
	defer cancel()
	left := writeIsolating(slices.Collect(maps.Values(held)),
		func(rows []models.CostUsage) error { return s.repo.Record(ctx, ouID, rows) },
		func(row models.CostUsage, err error) {
			code := ""
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) {
				code = pgErr.Code
			}
			s.logSkipped(log, "Rejected cost usage dropped", "costKey", row.CostKey.String(), "sqlState", code)
		})
	if len(left) > 0 {
		log.Error("Failed to record cost usage", "rows", len(left))
		again := heldCosts{}
		for _, row := range left {
			mergeCost(again, row)
		}
		s.coalesce(ouID, again)
	}
}

// checkCostSource validates the source of a cost row: 1 to 64 printable characters, no NUL.
func checkCostSource(source string) error {
	switch {
	case source == "":
		return errors.New("source is missing")
	case utf8.RuneCountInString(source) > models.MaxCostSourceLen:
		return fmt.Errorf("source is longer than %d characters", models.MaxCostSourceLen)
	case utils.HasUnstorableText(source):
		return errors.New("source has a NUL or invalid UTF-8")
	}
	for _, r := range source {
		if !unicode.IsPrint(r) {
			return errors.New("source has a character that is not printable")
		}
	}
	return nil
}

// costRow validates one reported cost total.
func costRow(ouID string, c models.ReportedCostUsage) (models.CostUsage, error) {
	month, err := time.Parse(time.DateOnly, c.Month)
	if err != nil {
		return models.CostUsage{}, errors.New("month: not a date")
	}
	key, err := uuid.Parse(c.CostKey)
	if err != nil {
		return models.CostUsage{}, errors.New("costKey: not a UUID")
	}
	if err := checkCostSource(c.Source); err != nil {
		return models.CostUsage{}, err
	}
	dims := models.CostDimensions{}
	for _, f := range []struct{ name, value string }{
		{models.CostDimLLMProvider, c.LLMProvider},
		{models.CostDimProject, c.Project},
		{models.CostDimAgent, c.Agent},
		{models.CostDimAPIKey, c.APIKey},
		{models.CostDimEnvironment, c.Environment},
		{models.CostDimUser, c.User},
		{models.CostDimModel, c.Model},
	} {
		// An unknown value has no key. llmProvider is stored as reported (it is never blank, which
		// checkCostDimensions enforces); the others trimmed.
		if v := strings.TrimSpace(f.value); v != "" {
			if f.name == models.CostDimLLMProvider {
				v = f.value
			}
			dims[f.name] = v
		}
	}
	if err := checkCostDimensions(dims, c); err != nil {
		return models.CostUsage{}, err
	}
	if err := checkAmount(c.Cost, min(c.MissingPriceRequests, c.UsageUnavailableRequests)); err != nil {
		return models.CostUsage{}, fmt.Errorf("cost: %w", err)
	}
	return models.CostUsage{
		OUID: ouID, Month: monthOf(month), CostKey: key, Source: c.Source,
		Dimensions: dims, Cost: c.Cost,
		MissingPriceRequests: c.MissingPriceRequests, UsageUnavailableRequests: c.UsageUnavailableRequests,
	}, nil
}

// maxCostDimensions is how many keys the dimensions of a cost row may have.
const maxCostDimensions = 16

// costDimensionMaxLen is the dimensions a cost row may have, with the longest value of each (the
// widths the dimensions had as columns). A future dimension is added by extending this set (and
// the groupBy and filter whitelist in cost_service.go, the REST enum and the console list); the
// table needs no migration.
var costDimensionMaxLen = map[string]int{
	models.CostDimProject:     maxProjectLen,
	models.CostDimAgent:       maxProjectLen,
	models.CostDimAPIKey:      maxTextLen,
	models.CostDimEnvironment: maxProjectLen,
	models.CostDimUser:        maxTextLen,
	models.CostDimLLMProvider: maxTextLen,
	models.CostDimModel:       maxTextLen,
}

// checkCostDimensions checks the dimensions of a cost row: only known keys, at most
// maxCostDimensions of them, llmProvider present, and every value within its limit, with no NUL
// or invalid UTF-8. The raw reported values are checked, not the trimmed ones, as before.
func checkCostDimensions(dims models.CostDimensions, c models.ReportedCostUsage) error {
	raw := map[string]string{
		models.CostDimLLMProvider: c.LLMProvider, models.CostDimProject: c.Project, models.CostDimAgent: c.Agent,
		models.CostDimAPIKey: c.APIKey, models.CostDimEnvironment: c.Environment,
		models.CostDimUser: c.User, models.CostDimModel: c.Model,
	}
	if len(dims) > maxCostDimensions {
		return fmt.Errorf("dimensions has %d keys, at most %d", len(dims), maxCostDimensions)
	}
	for _, name := range []string{
		models.CostDimLLMProvider, models.CostDimProject, models.CostDimAgent,
		models.CostDimAPIKey, models.CostDimEnvironment, models.CostDimUser, models.CostDimModel,
	} {
		if err := checkText(name, raw[name], costDimensionMaxLen[name], name == models.CostDimLLMProvider); err != nil {
			return err
		}
	}
	for k := range dims {
		if _, known := costDimensionMaxLen[k]; !known {
			return fmt.Errorf("dimension %q is not known", utils.SanitizeForLog(k))
		}
	}
	return nil
}

// monthOf is the first of t's UTC month.
func monthOf(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// costFirstMonth is the oldest kept month.
func costFirstMonth(now time.Time) time.Time {
	return monthOf(now).AddDate(0, -(costMonthsKept - 1), 0)
}

// dropOldMonthsOfAllOrgs deletes every organization's months before first, once per new first
// month. A failure is tried again with the next flush.
func (s *costReportService) dropOldMonthsOfAllOrgs(ctx context.Context, first time.Time) {
	s.retentionMu.Lock()
	done := s.sweptFrom.Equal(first)
	s.retentionMu.Unlock()
	if done {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, costWriteTimeout)
	defer cancel()
	deleted, err := s.repo.DeleteBeforeAllOrgs(ctx, first)
	if err != nil {
		slog.Error("Failed to delete cost usage older than the kept months", "error", err)
		return
	}
	s.retentionMu.Lock()
	s.sweptFrom = first
	s.retentionMu.Unlock()
	if deleted > 0 {
		slog.Info("Deleted cost usage older than the kept months", "rows", deleted)
	}
}
