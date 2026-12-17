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
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Scan worker settings.
const (
	shadowScanTick       = 5 * time.Second
	shadowScanLease      = 5 * time.Minute
	shadowScanRenewEvery = time.Minute
	// shadowScanMaxAttempts is how many times a connection's task is claimed
	// before it is given up: a worker that stops leaves its task to be taken
	// over when its lease runs out. A claim the worker released when it was
	// stopping is not counted.
	shadowScanMaxAttempts = 3
	// shadowScanProgressEvery bounds how often a running connection writes
	// the calls it made so far; its start and end are written at once.
	shadowScanProgressEvery = 2 * time.Second
	// shadowScanWatchEvery is how often the worker checks that its running
	// connections' scans were not cancelled.
	shadowScanWatchEvery = 3 * time.Second
	// shadowScanReleaseTimeout bounds the write that releases the lease of a
	// task the worker stopped, so a stop never waits long on the database.
	shadowScanReleaseTimeout = 5 * time.Second
	// shadowScanStuckGrace is how long a connector may run past its time
	// limit before the worker gives up on it. Every call has its own 30 second
	// timeout, so a connector that honours its context stops well within it.
	shadowScanStuckGrace = 2 * time.Minute
	// shadowScanGiveUpTimeout bounds, all together, the writes that fail the
	// connections the watch gives up on in one pass, with the scan finishes
	// they may bring, so the watch soon renews the other leases again. A
	// write cut by this limit or by a stop is not tried again: its task,
	// still leased, is taken over when its lease runs out.
	shadowScanGiveUpTimeout = time.Minute
	// shadowScanStopWait bounds how long a stopping worker waits for its
	// running connections to end. One whose connector honours its context
	// ends within the release timeout; one that does not is left behind,
	// and another worker takes it over when its lease runs out.
	shadowScanStopWait = 10 * time.Second
)

// Defaults of the scan slot settings, for a configuration that has none.
const (
	// Each slot can hold a reply of up to 32 MiB while it is read and
	// decoded, and the agents its connection keeps until they are saved:
	// about 128 MiB at worst. 4 slots reach the chart's 512 MiB limit only
	// when every one is at its worst at once.
	defaultShadowScanSlots              = 4
	defaultShadowOrgConnectionLimit     = 2
	defaultShadowOrgConnectionBusyLimit = 1
)

// Defaults of the scan time limits, for a configuration that has none.
const (
	defaultShadowConnectionTimeLimit        = 10 * time.Minute
	defaultShadowGoogleConnectionTimeLimit  = 15 * time.Minute
	defaultShadowBedrockConnectionTimeLimit = 20 * time.Minute
	defaultShadowScanTimeLimit              = 60 * time.Minute
)

// shadowScanTimeLimits bound how long a platform scan takes.
type shadowScanTimeLimits struct {
	// connection bounds one connection's scan; google and bedrock replace it
	// for those platforms, whose listings call every region or location.
	connection, google, bedrock time.Duration
	// scan bounds the whole scan, from its start: a takeover cannot extend
	// it, and a connection not started by then is not scanned.
	scan time.Duration
}

// forProvider is the time limit of a connection of provider.
func (l shadowScanTimeLimits) forProvider(provider string) time.Duration {
	switch provider {
	case models.ShadowProviderGoogle:
		return l.google
	case models.ShadowProviderBedrock:
		return l.bedrock
	default:
		return l.connection
	}
}

// errShadowScanCancelled is the cause of a running connection's context when
// the user cancelled its scan, or when its lease ran out and another worker
// took it over.
var errShadowScanCancelled = errors.New("the scan was cancelled or taken over by another worker")

// errShadowConnectorStuck is the cause of a running connection's context
// when its connector ran past its time limit and the worker gave up on it.
var errShadowConnectorStuck = errors.New("the connector did not stop at its time limit")

// Connection outcomes in a scan result.
const (
	shadowConnectionOK      = "ok"
	shadowConnectionPartial = "partial"
	shadowConnectionFailed  = "failed"
)

// ShadowAgentScanner runs queued Shadow Agent Discovery scans in the
// background. Each connection of a scan is a task, leased in the database,
// so several service replicas can run one scan's connections and share
// their slots fairly between organizations; a task whose worker stopped is
// picked up again when its lease runs out.
type ShadowAgentScanner interface {
	Start(ctx context.Context) error
	Stop() error
	// RunOnce claims due tasks and runs them, claiming more as they end,
	// until none is left to claim; then it returns.
	RunOnce(ctx context.Context)
}

type shadowAgentScanner struct {
	repo          repositories.ShadowAgentRepository
	connectors    ShadowConnectors
	encryptionKey []byte
	logger        *slog.Logger
	now           func() time.Time
	progressEvery time.Duration
	watchEvery    time.Duration
	renewEvery    time.Duration
	limits        repositories.ShadowScanClaimLimits
	timeLimits    shadowScanTimeLimits
	// stuckGrace is how long a connector may run past its time limit.
	stuckGrace time.Duration
	// stopWait is how long a stopping worker waits for its running tasks.
	stopWait time.Duration
	// giveUpTimeout bounds the writes of one pass of stopStuck.
	giveUpTimeout time.Duration

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	// running are the tasks this worker runs, by task and attempt: a task
	// this worker claims again after its lease ran out is a second run, and
	// both count against the slots until they end.
	running map[repositories.ShadowScanTaskRef]*shadowTaskRun
	// ended gets a value when a task ends, so its slot is filled at once.
	ended chan struct{}
	tasks sync.WaitGroup
}

// shadowTaskRun is a task this worker runs: one connection of a scan. It
// holds that connection's data only.
type shadowTaskRun struct {
	ref  repositories.ShadowScanTaskRef
	task models.ShadowScanTask
	// scan is the task's scan, without its results.
	scan models.ShadowScan
	// stored is how many agents the scan's other connections had saved when
	// the task was claimed.
	stored int
	// prev is the connection's result an earlier attempt left, if any.
	prev models.ShadowScanConnectionResult
	// timeLimited says a time limit cut the connection's scan: its result
	// is partial and says which limit stopped it.
	timeLimited bool
	cancel      context.CancelCauseFunc
	progress    *shadowTaskProgress
	// leave frees the task's slot, once: when the run ends, or when the
	// worker gives up on a connector that ran past its time limit.
	leave func()

	// mu guards the connector's deadline, which the watch reads.
	mu sync.Mutex
	// stuckAfter is when the worker gives up on the running connector, and
	// limitText the limit it ran past; zero while no connector runs.
	stuckAfter time.Time
	limitText  string
}

// connectorRunning records that the connector runs until deadline, under
// the limit limitText says, and may run until stuckAfter.
func (r *shadowTaskRun) connectorRunning(stuckAfter time.Time, limitText string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stuckAfter, r.limitText = stuckAfter, limitText
}

// connectorEnded records that the connector returned: what is left (saving
// what it found) is not given up on.
func (r *shadowTaskRun) connectorEnded() {
	r.connectorRunning(time.Time{}, "")
}

// giveUpIfStuck gives up on the connector when it still runs past
// stuckAfter at now: it ends the task's context, so the run saves nothing,
// and returns the limit the connector ran past. It does both under mu, so a
// connector that returns at the same moment either ended first, and its
// result is saved, or finds its context ended, and saves nothing.
func (r *shadowTaskRun) giveUpIfStuck(now time.Time) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stuckAfter.IsZero() || !now.After(r.stuckAfter) {
		return "", false
	}
	r.cancel(errShadowConnectorStuck)
	return r.limitText, true
}

// NewShadowAgentScanner creates the scan worker. Its slots, the organization
// limits and the time limits come from the configuration.
func NewShadowAgentScanner(
	repo repositories.ShadowAgentRepository, connectors ShadowConnectors, encryptionKey []byte, logger *slog.Logger,
) ShadowAgentScanner {
	cfg := config.GetConfig()
	return &shadowAgentScanner{
		repo: repo, connectors: connectors, encryptionKey: encryptionKey,
		logger: logger.With("component", "shadow-agent-scanner"), now: time.Now,
		progressEvery: shadowScanProgressEvery, watchEvery: shadowScanWatchEvery, renewEvery: shadowScanRenewEvery,
		stuckGrace: shadowScanStuckGrace, stopWait: shadowScanStopWait, giveUpTimeout: shadowScanGiveUpTimeout,
		limits: repositories.ShadowScanClaimLimits{
			Slots:        positiveOr(cfg.AgentDiscoveryAIPlatformScanSlots, defaultShadowScanSlots),
			OrgLimit:     positiveOr(cfg.AgentDiscoveryAIPlatformScanSourcesPerOrg, defaultShadowOrgConnectionLimit),
			OrgBusyLimit: positiveOr(cfg.AgentDiscoveryAIPlatformScanSourcesPerOrgBusy, defaultShadowOrgConnectionBusyLimit),
		},
		timeLimits: shadowScanTimeLimits{
			connection: positiveOr(cfg.AgentDiscoveryAIPlatformSourceTimeLimit, defaultShadowConnectionTimeLimit),
			google:     positiveOr(cfg.AgentDiscoveryAIPlatformGoogleSourceTimeLimit, defaultShadowGoogleConnectionTimeLimit),
			bedrock:    positiveOr(cfg.AgentDiscoveryAIPlatformBedrockSourceTimeLimit, defaultShadowBedrockConnectionTimeLimit),
			scan:       positiveOr(cfg.AgentDiscoveryAIPlatformScanTimeLimit, defaultShadowScanTimeLimit),
		},
		running: map[repositories.ShadowScanTaskRef]*shadowTaskRun{},
		ended:   make(chan struct{}, 1),
	}
}

// positiveOr returns n, or def when n is not positive.
func positiveOr[T int | time.Duration](n, def T) T {
	if n > 0 {
		return n
	}
	return def
}

func (s *shadowAgentScanner) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return errors.New("shadow agent scanner already started")
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		watched := make(chan struct{})
		go func() {
			defer close(watched)
			s.watch(runCtx)
		}()
		ticker := time.NewTicker(shadowScanTick)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				// No more claims. The running tasks' contexts end with runCtx,
				// so they save nothing and release their leases: another worker
				// (or this one after a restart) takes them over at once.
				s.waitTasks()
				<-watched
				return
			case <-ticker.C:
			case <-s.ended:
			}
			s.fill(runCtx)
		}
	}()
	s.logger.Info("Shadow agent scanner started", "slots", s.limits.Slots,
		"orgLimit", s.limits.OrgLimit, "orgBusyLimit", s.limits.OrgBusyLimit,
		"agentDiscoveryAiPlatformSourceTimeLimit", s.timeLimits.connection, "agentDiscoveryAiPlatformGoogleSourceTimeLimit", s.timeLimits.google,
		"agentDiscoveryAiPlatformBedrockSourceTimeLimit", s.timeLimits.bedrock, "agentDiscoveryAiPlatformScanTimeLimit", s.timeLimits.scan)
	return nil
}

func (s *shadowAgentScanner) Stop() error {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.cancel = nil
	s.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	<-done
	return nil
}

func (s *shadowAgentScanner) RunOnce(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		s.watch(runCtx)
	}()
loop:
	for {
		// Read before the claim: a task that ends between the claim and the
		// read could leave a waiting connection unclaimed.
		busy := s.runningCount() > 0
		if s.fill(runCtx) == 0 && !busy {
			break
		}
		select {
		case <-ctx.Done():
			break loop
		case <-s.ended:
		}
	}
	s.waitTasks()
	cancel()
	<-watched
}

// waitTasks waits for the running tasks to end, at most stopWait. A
// connector that ignores its context may never return: its task is left
// behind, still leased, and another worker takes it over when the lease
// runs out. Its slot is freed, so the wait ends and a later start is clean.
func (s *shadowAgentScanner) waitTasks() {
	waited := make(chan struct{})
	go func() {
		s.tasks.Wait()
		close(waited)
	}()
	timer := time.NewTimer(s.stopWait)
	defer timer.Stop()
	select {
	case <-waited:
		return
	case <-timer.C:
	}
	runs := s.runs()
	s.logger.Warn("Shadow agent scanner stopped without waiting for connectors that did not stop",
		"running", len(runs))
	for _, run := range runs {
		run.leave()
	}
	<-waited
}

func (s *shadowAgentScanner) runningCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.running)
}

// runs returns the tasks this worker runs.
func (s *shadowAgentScanner) runs() []*shadowTaskRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*shadowTaskRun, 0, len(s.running))
	for _, r := range s.running {
		out = append(out, r)
	}
	return out
}

// fill claims tasks for this worker's free slots and starts them, and
// returns how many it started. Pending source code scans have no tasks: each
// waits for its results until they are published or uploaded, or it is
// cancelled.
func (s *shadowAgentScanner) fill(ctx context.Context) int {
	free := s.limits.Slots - s.runningCount()
	if free <= 0 || ctx.Err() != nil {
		return 0
	}
	limits := s.limits
	limits.Slots = free
	claims, err := s.repo.ClaimScanTasks(ctx, s.now().UTC(), shadowScanLease, limits)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Error("Failed to claim shadow agent scan tasks", "error", err)
		}
		return 0
	}
	for i := range claims {
		s.start(ctx, &claims[i])
	}
	return len(claims)
}

// start runs a claimed task in the background.
func (s *shadowAgentScanner) start(ctx context.Context, claim *repositories.ShadowClaimedTask) {
	t := claim.Task
	run := &shadowTaskRun{
		ref:  repositories.ShadowScanTaskRef{ID: t.ID, ScanID: t.ScanID, Attempt: t.Attempts},
		task: t,
	}
	// Only this connection's part of the scan's results is kept.
	for _, r := range claim.Scan.Results {
		if r.ConnectionID == t.ConnectionID {
			run.prev = r
		} else {
			run.stored += r.FindingsCount
		}
	}
	run.scan = claim.Scan
	run.scan.Results = nil
	taskCtx, cancel := context.WithCancelCause(ctx)
	run.cancel = cancel
	log := s.logger.With("orgId", t.OUID, "scanId", t.ScanID, "taskId", t.ID, "connectionId", t.ConnectionID)
	run.progress = newShadowTaskProgress(run.ref, t.ConnectionID, s.repo, cancel, log)

	var left sync.Once
	run.leave = func() {
		left.Do(func() {
			s.mu.Lock()
			if s.running[run.ref] == run {
				delete(s.running, run.ref)
			}
			s.mu.Unlock()
			s.tasks.Done()
			select {
			case s.ended <- struct{}{}:
			default:
			}
		})
	}

	s.mu.Lock()
	for ref, older := range s.running {
		if ref.ID == t.ID {
			// This worker ran the task before its lease ran out and the claim
			// took it over: the older run's writes are fenced, so it stops,
			// and it stays tracked until it ends.
			older.cancel(errShadowScanCancelled)
		}
	}
	s.running[run.ref] = run
	s.mu.Unlock()
	s.tasks.Add(1)
	go func() {
		defer func() {
			cancel(nil)
			run.leave()
		}()
		s.runTask(taskCtx, run, log)
	}()
}

// runTask scans a task's connection and records its result. When it was the
// scan's last connection, it finishes the scan.
func (s *shadowAgentScanner) runTask(ctx context.Context, run *shadowTaskRun, log *slog.Logger) {
	// The result is recorded even when the worker starts stopping after the
	// connection ended.
	record := context.WithoutCancel(ctx)
	attempt := run.task.Attempts - run.task.Releases
	if attempt > shadowScanMaxAttempts {
		s.finishTask(record, run, s.givenUp(record, run), nil, log)
		return
	}
	if !s.now().Before(s.scanDeadline(run)) {
		// The scan ran out of time before this connection started.
		res := s.endedWithoutRunning(record, run, fmt.Sprintf("Not scanned: the scan reached its %s time limit.",
			shadowLimitText(s.timeLimits.scan)))
		log.Info("Shadow agent scan of a connection skipped: the scan reached its time limit")
		s.finishTask(record, run, res, nil, log)
		return
	}
	log.Info("Shadow agent scan of a connection started", "attempt", attempt)
	res, in := s.scanConnection(ctx, record, run, log)
	if ctx.Err() != nil {
		// The scan was cancelled or taken over, or this worker is stopping:
		// nothing the connection found is saved.
		cause := context.Cause(ctx)
		log.Info("Shadow agent scan of a connection stopped", "cause", cause)
		if !errors.Is(cause, errShadowScanCancelled) && !errors.Is(cause, errShadowConnectorStuck) {
			s.releaseLease(record, run, log)
		}
		return
	}
	s.finishTask(record, run, res, in, log)
}

// releaseLease ends the lease of a task this worker stopped running because
// it is stopping, so that the claim takes the task over at once rather than
// when the lease runs out, and its organization's slot is not held by a task
// nobody runs. The write is fenced by the task's claim. The attempt is not
// counted, so a rolling restart does not use up the task's attempts.
func (s *shadowAgentScanner) releaseLease(ctx context.Context, run *shadowTaskRun, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(ctx, shadowScanReleaseTimeout)
	defer cancel()
	if _, err := s.repo.ReleaseScanTaskLease(ctx, run.ref, s.now().UTC()); err != nil {
		log.Warn("Failed to release a stopped connection's lease; it is taken over when the lease runs out", "error", err)
	}
}

// givenUp is the result of a connection whose workers stopped too many
// times: it fails, and keeps the calls its last attempt recorded.
func (s *shadowAgentScanner) givenUp(ctx context.Context, run *shadowTaskRun) models.ShadowScanConnectionResult {
	return s.endedWithoutRunning(ctx, run, fmt.Sprintf("gave up after %d attempts", shadowScanMaxAttempts))
}

// scanDeadline is when a task's scan runs out of time: its time limit after
// it started. The scan's start is set when its first task is claimed.
func (s *shadowAgentScanner) scanDeadline(run *shadowTaskRun) time.Time {
	started := s.now().UTC()
	if run.scan.StartedAt != nil {
		started = *run.scan.StartedAt
	}
	return started.Add(s.timeLimits.scan)
}

// shadowLimitText says a time limit in words: "60 minute", "90 second".
func shadowLimitText(d time.Duration) string {
	switch {
	case d%time.Minute == 0:
		return fmt.Sprintf("%d minute", d/time.Minute)
	case d%time.Second == 0 && d < time.Minute:
		return fmt.Sprintf("%d second", d/time.Second)
	default:
		return d.String()
	}
}

// endedWithoutRunning is the failed result, with message, of a connection
// its task ends without scanning. It keeps the calls an earlier attempt
// recorded.
func (s *shadowAgentScanner) endedWithoutRunning(
	ctx context.Context, run *shadowTaskRun, message string,
) models.ShadowScanConnectionResult {
	res := run.prev
	res.ConnectionID = run.task.ConnectionID
	res.Outcome, res.FindingsCount, res.FinishedAt = shadowConnectionFailed, 0, nil
	res.Message = message
	if res.Calls == nil {
		res.Calls = []models.ShadowScanCallResult{}
	}
	if res.ConnectionName == "" {
		if id, err := uuid.Parse(run.task.ConnectionID); err == nil {
			if c, err := s.repo.GetConnection(ctx, run.task.OUID, id); err == nil {
				res.ConnectionName, res.Provider = c.Name, c.Provider
			}
		}
	}
	return res
}

// finishTask saves a connection's result with its agents (in, nil when it
// found none) and ends its task. A result that cannot be saved fails the
// connection instead.
func (s *shadowAgentScanner) finishTask(
	ctx context.Context, run *shadowTaskRun, res models.ShadowScanConnectionResult,
	in *repositories.ShadowConnectionApply, log *slog.Logger,
) {
	if res.FinishedAt == nil {
		finished := s.now().UTC()
		res.FinishedAt = &finished
	}
	apply := repositories.ShadowConnectionApply{OUID: run.scan.OUID, ScanID: run.scan.ID}
	if in != nil {
		apply = *in
	} else if id, err := uuid.Parse(run.task.ConnectionID); err == nil {
		apply.ConnectionID = id
	}
	apply.Task, apply.Result, apply.MaxScanAgents = &run.ref, &res, sa.MaxScanAgents
	if in != nil && !hasAgentLimitCall(res.Calls) {
		// Connections running elsewhere may have used up the scan's agent
		// limit first: then this one keeps fewer, and says so.
		over := res
		over.Calls = append(append([]models.ShadowScanCallResult(nil), res.Calls...), agentLimitCall())
		if !run.timeLimited {
			// A connection cut by a time limit stays partial and keeps
			// saying so; its calls show the agent limit too.
			over.Outcome, over.Message = connectionOutcome(over.Calls)
		}
		apply.OverLimitResult = &over
	}
	done, err := run.progress.applyFinal(func() (repositories.ShadowScanTaskFinish, error) {
		return s.repo.FinishScanTask(ctx, apply)
	})
	// A write a stop cut is not tried again: the task runs again when its
	// lease runs out.
	if err != nil && !errors.Is(err, utils.ErrShadowScanNotRunning) && ctx.Err() == nil {
		log.Error("Failed to save a connection's scan result", "error", err)
		failed := res
		failed.Outcome, failed.Message = shadowConnectionFailed, "failed to save what the scan found"
		apply = repositories.ShadowConnectionApply{
			OUID: apply.OUID, ConnectionID: apply.ConnectionID, ScanID: apply.ScanID, Task: &run.ref, Result: &failed,
		}
		done, err = run.progress.applyFinal(func() (repositories.ShadowScanTaskFinish, error) {
			return s.repo.FinishScanTask(ctx, apply)
		})
	}
	switch {
	case errors.Is(err, utils.ErrShadowScanNotRunning):
		log.Info("Shadow agent scan was cancelled or taken over by another worker before the connection's result " +
			"was saved; nothing it found is saved")
		return
	case err != nil && errors.Is(ctx.Err(), context.Canceled):
		log.Info("A connection's scan did not end because the worker is stopping; "+
			"it runs again when its lease runs out", "error", err)
		return
	case err != nil:
		log.Error("Failed to end a connection's scan; it runs again when its lease runs out", "error", err)
		return
	}
	log.Info("Shadow agent scan of a connection finished", "agents", done.Written, "agentLimitReached", done.LimitReached)
	if done.ScanFinished {
		s.scanFinished(ctx, &run.scan, done, log)
	}
}

// scanFinished runs once a scan's last connection ended and the scan was
// finished with it.
func (s *shadowAgentScanner) scanFinished(
	ctx context.Context, scan *models.ShadowScan, done repositories.ShadowScanTaskFinish, log *slog.Logger,
) {
	if err := s.correlate(ctx, scan.OUID); err != nil {
		log.Error("Failed to correlate agents across connections", "error", err)
	}
	log.Info("Shadow agent scan finished", "status", done.ScanStatus, "agents", done.ScanFindings)
	pruneShadowScans(ctx, s.repo, log, scan.OUID, scan.ConnectionIDs)
}

func hasAgentLimitCall(calls []models.ShadowScanCallResult) bool {
	for _, c := range calls {
		if c.Call == agentLimitCallName {
			return true
		}
	}
	return false
}

// watch runs while the worker runs: it writes its running connections'
// progress, renews their leases, and cancels a connection whose task no
// longer runs under this worker's claim (the user cancelled the scan, or the
// lease ran out and another worker took it over). Nothing is written for it
// after that.
func (s *shadowAgentScanner) watch(ctx context.Context) {
	progressTick := time.NewTicker(s.progressEvery)
	defer progressTick.Stop()
	watchTick := time.NewTicker(s.watchEvery)
	defer watchTick.Stop()
	leaseTick := time.NewTicker(s.renewEvery)
	defer leaseTick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-progressTick.C:
			for _, run := range s.runs() {
				run.progress.flush(ctx)
			}
		case <-watchTick.C:
			runs := s.runs()
			if len(runs) == 0 {
				continue
			}
			live, err := s.repo.LiveScanTasks(ctx, shadowTaskRefs(runs))
			if err != nil {
				if ctx.Err() == nil {
					s.logger.Warn("Failed to check whether running scans were cancelled", "error", err)
				}
				continue
			}
			cancelShadowTasksNotIn(runs, live)
		case <-leaseTick.C:
			runs := s.stopStuck(ctx, s.runs())
			if len(runs) == 0 {
				continue
			}
			now := s.now().UTC()
			renewed, err := s.repo.RenewScanTaskLeases(ctx, shadowTaskRefs(runs), now, now.Add(shadowScanLease))
			if err != nil {
				if ctx.Err() == nil {
					s.logger.Warn("Failed to renew the scan task leases", "error", err)
				}
				continue
			}
			cancelShadowTasksNotIn(runs, renewed)
		}
	}
}

// stopStuck gives up on the runs whose connector ran past its time limit by
// more than the grace, and returns the others. Such a connector ignores its
// context, so it may never return: its connection fails with the calls it
// made so far and saves no agents, its slot is freed for another task, and
// its lease is no longer renewed. The worker does not wait for it to stop.
// The writes that fail the connections end with ctx, so a stop never waits
// on them, and share one time limit, so the pass soon returns to renew the
// other leases; a connection whose write was cut runs again when its lease
// runs out.
func (s *shadowAgentScanner) stopStuck(ctx context.Context, runs []*shadowTaskRun) []*shadowTaskRun {
	now := s.now().UTC()
	finishCtx, cancel := context.WithTimeout(ctx, s.giveUpTimeout)
	defer cancel()
	keep := runs[:0]
	for _, run := range runs {
		limitText, stuck := run.giveUpIfStuck(now)
		if !stuck {
			keep = append(keep, run)
			continue
		}
		log := s.logger.With("orgId", run.task.OUID, "scanId", run.task.ScanID, "taskId", run.task.ID,
			"connectionId", run.task.ConnectionID)
		log.Error("Shadow agent connector did not stop at its time limit; its connection fails and its slot is freed",
			"limit", limitText)
		res := run.progress.snapshot()
		res.Outcome = shadowConnectionFailed
		res.Message = "Stopped: " + limitText + ", but its platform calls did not end; nothing it found is saved."
		s.finishTask(finishCtx, run, res, nil, log)
		run.leave()
	}
	return keep
}

func shadowTaskRefs(runs []*shadowTaskRun) []repositories.ShadowScanTaskRef {
	out := make([]repositories.ShadowScanTaskRef, len(runs))
	for i, r := range runs {
		out[i] = r.ref
	}
	return out
}

// cancelShadowTasksNotIn cancels the runs whose task is not in ids.
func cancelShadowTasksNotIn(runs []*shadowTaskRun, ids []uuid.UUID) {
	keep := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		keep[id] = true
	}
	for _, r := range runs {
		if !keep[r.ref.ID] {
			r.cancel(errShadowScanCancelled)
		}
	}
}

// shadowTaskProgress holds a running connection's result so far and writes
// it to its scan. The connector records calls concurrently, so every change
// takes mu; writes take writeMu, so a write never replaces a newer one.
type shadowTaskProgress struct {
	ref    repositories.ShadowScanTaskRef
	repo   repositories.ShadowAgentRepository
	cancel context.CancelCauseFunc
	log    *slog.Logger

	writeMu sync.Mutex
	mu      sync.Mutex
	result  models.ShadowScanConnectionResult
	dirty   bool
	// final is set once the final result is saved: nothing more is written.
	final bool
}

func newShadowTaskProgress(
	ref repositories.ShadowScanTaskRef, connectionID string, repo repositories.ShadowAgentRepository,
	cancel context.CancelCauseFunc, log *slog.Logger,
) *shadowTaskProgress {
	return &shadowTaskProgress{
		ref: ref, repo: repo, cancel: cancel, log: log,
		result: models.ShadowScanConnectionResult{
			ConnectionID: connectionID, Outcome: models.ShadowConnectionQueued, Calls: []models.ShadowScanCallResult{},
		},
	}
}

// start marks the connection running and writes the progress.
func (p *shadowTaskProgress) start(ctx context.Context, name, provider string, at time.Time) {
	p.mu.Lock()
	r := &p.result
	r.ConnectionName, r.Provider, r.Outcome, r.StartedAt = name, provider, models.ShadowConnectionRunning, &at
	p.dirty = true
	p.mu.Unlock()
	p.flush(ctx)
}

// calls records the calls the connection made so far; the next tick writes
// them.
func (p *shadowTaskProgress) calls(calls []models.ShadowScanCallResult) {
	calls = sanitizeCalls(calls)
	p.mu.Lock()
	p.result.Calls = calls
	p.dirty = true
	p.mu.Unlock()
}

// snapshot returns the connection's result so far.
func (p *shadowTaskProgress) snapshot() models.ShadowScanConnectionResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.result
	out.Calls = append([]models.ShadowScanCallResult{}, p.result.Calls...)
	return out
}

// applyFinal runs apply, which saves the connection's agents and final
// result. It holds the write lock throughout, so no progress taken before
// the apply is written after it, and once the apply saved (or found the task
// no longer running) no progress is written at all.
func (p *shadowTaskProgress) applyFinal(
	apply func() (repositories.ShadowScanTaskFinish, error),
) (repositories.ShadowScanTaskFinish, error) {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	out, err := apply()
	if err == nil || errors.Is(err, utils.ErrShadowScanNotRunning) {
		p.mu.Lock()
		p.final = true
		p.mu.Unlock()
	}
	return out, err
}

// flush writes the progress when it changed. A failed write is retried by
// the next one and never fails the connection; a task that no longer runs
// under its claim was cancelled or taken over, so its context is cancelled.
// It does not wait while the final result is being written, so a slow write
// never holds up the renewal of the other leases; the progress stays to be
// written by a later flush.
func (p *shadowTaskProgress) flush(ctx context.Context) {
	if !p.writeMu.TryLock() {
		return
	}
	defer p.writeMu.Unlock()
	p.mu.Lock()
	if !p.dirty || p.final {
		p.mu.Unlock()
		return
	}
	snapshot := p.result
	snapshot.Calls = append([]models.ShadowScanCallResult(nil), p.result.Calls...)
	p.dirty = false
	p.mu.Unlock()
	running, err := p.repo.UpdateScanTaskProgress(ctx, p.ref, snapshot)
	if err != nil {
		p.mu.Lock()
		p.dirty = true
		p.mu.Unlock()
		if ctx.Err() == nil {
			p.log.Warn("Failed to record the scan progress", "error", err)
		}
		return
	}
	if !running {
		p.cancel(errShadowScanCancelled)
	}
}

// scanConnection runs a task's connection and returns its result and, when
// the connector ran, what it found, ready to save. A failure here fails only
// this connection's part of the scan.
//
// ctx is the task's context: when it ends (the scan was cancelled or taken
// over, or the worker is stopping), the caller saves nothing.
func (s *shadowAgentScanner) scanConnection(
	ctx, record context.Context, run *shadowTaskRun, log *slog.Logger,
) (models.ShadowScanConnectionResult, *repositories.ShadowConnectionApply) {
	scan, idStr := &run.scan, run.task.ConnectionID
	connStarted := s.now().UTC()
	res := models.ShadowScanConnectionResult{
		ConnectionID: idStr, Outcome: shadowConnectionFailed, Calls: []models.ShadowScanCallResult{}, StartedAt: &connStarted,
	}
	if ctx.Err() != nil {
		return res, nil
	}
	id, err := uuid.Parse(idStr)
	if err != nil {
		res.Message = "invalid connection ID"
		return res, nil
	}
	c, err := s.repo.GetConnection(ctx, scan.OUID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			res.Message = "the connection was deleted"
		} else {
			res.Message = "failed to load the connection"
			if ctx.Err() == nil {
				log.Error("Failed to load a connection", "error", err)
			}
		}
		return res, nil
	}
	res.ConnectionName, res.Provider = c.Name, c.Provider
	if spec, ok := sa.Provider(c.Provider); ok && !spec.CloudScanned() {
		// A scan queued before the platform stopped being scanned (Bring
		// your own inventory now takes uploaded files): nothing to read.
		res.Outcome, res.Message = models.ShadowCallSkipped, "not scanned: "+shadowNotScannedReason(spec)
		return res, nil
	}
	connector, ok := s.connectors[c.Provider]
	if !ok {
		res.Message = "no connector for this platform"
		return res, nil
	}
	conn, err := shadowRuntimeConnection(c, s.encryptionKey)
	if err != nil {
		res.Message = "the stored credential cannot be decrypted; enter it again"
		log.Error("Failed to decrypt a connection credential", "error", err)
		return res, nil
	}
	run.progress.start(record, c.Name, c.Provider, connStarted)
	if ctx.Err() != nil {
		return res, nil // the scan was cancelled before it got here
	}
	// The connection's time limit, or the scan's when that comes first.
	connLimit := s.timeLimits.forProvider(c.Provider)
	deadline, limitText := connStarted.Add(connLimit), "the connection reached its "+shadowLimitText(connLimit)+" time limit"
	if scanDeadline := s.scanDeadline(run); scanDeadline.Before(deadline) {
		deadline, limitText = scanDeadline, "the scan reached its "+shadowLimitText(s.timeLimits.scan)+" time limit"
	}
	if !s.now().Before(s.scanDeadline(run)) {
		// The scan ran out of time while the connection was being prepared.
		log.Info("Shadow agent scan of a connection skipped: the scan reached its time limit")
		return s.endedWithoutRunning(record, run, fmt.Sprintf("Not scanned: the scan reached its %s time limit.",
			shadowLimitText(s.timeLimits.scan))), nil
	}
	cctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	cctx = sa.WithCallObserver(cctx, func(calls []models.ShadowScanCallResult) { run.progress.calls(calls) })
	// The scan's agent limit, less what its other connections saved; it is
	// checked again when the agents are saved, since connections of the
	// scan may run at the same time.
	limit := sa.NewAgentLimit(int64(max(sa.MaxScanAgents-run.stored, 0)))
	cctx = sa.WithAgentLimit(cctx, limit)
	run.connectorRunning(deadline.Add(s.stuckGrace), limitText)
	out := runConnector(cctx, connector, conn, log)
	run.connectorEnded()
	if limit.Reached() {
		// Some agents were not kept: the results are partial, so the agents
		// not kept are not marked as gone.
		out.Calls = append(out.Calls, agentLimitCall())
	}
	res.Calls = sanitizeCalls(out.Calls)
	if ctx.Err() != nil {
		return res, nil
	}
	res.Outcome, res.Message = connectionOutcome(res.Calls)
	// A listing is complete only when every call succeeded (or was skipped
	// on purpose) and the scan was not cut short.
	timeLimited := cctx.Err() != nil
	complete := res.Outcome == shadowConnectionOK && !timeLimited
	if timeLimited {
		// Cut by a time limit: what was found is kept, and nothing is marked
		// gone.
		res.Outcome, res.Message = shadowConnectionPartial, "Stopped: "+limitText+"; the results are partial."
		run.timeLimited = true
		log.Info("Shadow agent scan of a connection reached its time limit", "limit", limitText)
	}
	finished := s.now().UTC()
	res.FinishedAt = &finished
	startedAt := connStarted
	if scan.StartedAt != nil {
		startedAt = *scan.StartedAt
	}
	in := toShadowApply(scan, c, out, startedAt, finished, complete, log)
	return res, &in
}

// shadowNotScannedReason says where the agents of a platform a cloud scan
// does not read come from.
func shadowNotScannedReason(spec sa.ProviderSpec) string {
	if spec.FileUpload {
		return "its agents come from uploaded inventory files"
	}
	return "its repositories are scanned by the scan command"
}

// runConnector runs a connector, turning a panic into a failed result so one
// provider cannot take the worker down.
func runConnector(ctx context.Context, c sa.Connector, conn sa.Connection, log *slog.Logger) (out *sa.Result) {
	defer func() {
		if r := recover(); r != nil {
			log.Error("Shadow agent connector panicked", "provider", conn.Provider, "connectionId", conn.ID)
			out = &sa.Result{Calls: []models.ShadowScanCallResult{{Call: "scan", Outcome: models.ShadowCallFailed, Message: "internal error in the connector"}}}
		}
	}()
	out = c.Scan(ctx, conn)
	if out == nil {
		out = &sa.Result{}
	}
	return out
}

func sanitizeCalls(calls []models.ShadowScanCallResult) []models.ShadowScanCallResult {
	out := make([]models.ShadowScanCallResult, 0, len(calls))
	for _, c := range calls {
		c.Call = sa.Truncate(c.Call, 200)
		c.Message = sa.ScrubText(c.Message)
		out = append(out, c)
	}
	return out
}

// agentLimitCallName names the call agentLimitCall returns.
const agentLimitCallName = "agent limit"

// agentLimitCall is the failed call a connection gets when the scan kept its
// maximum of agents before this connection's were all kept.
func agentLimitCall() models.ShadowScanCallResult {
	return models.ShadowScanCallResult{
		Call:    agentLimitCallName,
		Outcome: models.ShadowCallFailed,
		Message: fmt.Sprintf("this scan kept its maximum of %d agents, so later agents were not kept; the results are partial", sa.MaxScanAgents),
	}
}

// connectionOutcome summarizes a connection's calls: skipped when every call
// was skipped on purpose (nothing read), ok when every call
// succeeded or was skipped on purpose, auth_failed when the credential was
// refused and nothing was read, failed when nothing succeeded, partial
// otherwise.
func connectionOutcome(calls []models.ShadowScanCallResult) (string, string) {
	okCalls, failed, authFailed, skipped := 0, 0, 0, 0
	var firstErr, firstSkip string
	for _, c := range calls {
		switch c.Outcome {
		case models.ShadowCallOK:
			okCalls++
		case models.ShadowCallSkipped:
			skipped++
			if firstSkip == "" {
				firstSkip = c.Call + ": " + c.Message
			}
		default:
			failed++
			if c.Outcome == models.ShadowCallAuthFailed {
				authFailed++
			}
			if firstErr == "" {
				firstErr = c.Call + ": " + c.Message
			}
		}
	}
	switch {
	case failed == 0 && okCalls == 0 && skipped > 0:
		// Nothing was read on purpose (a source host until its analysis
		// exists): skipped, which does not fail the scan.
		return models.ShadowCallSkipped, sa.ScrubText(firstSkip)
	case failed == 0:
		return shadowConnectionOK, ""
	case okCalls == 0 && authFailed > 0:
		return models.ShadowCallAuthFailed, sa.ScrubText(firstErr)
	case okCalls == 0:
		return shadowConnectionFailed, sa.ScrubText(firstErr)
	default:
		return shadowConnectionPartial, sa.ScrubText(fmt.Sprintf("%d of %d calls failed; %s", failed, failed+okCalls, firstErr))
	}
}

// toShadowApply converts a connector result into what the repository
// stores, applying the retention rules once more: attributes through the
// allow-list, owner hints minimised, names scrubbed, and only evidence codes
// from the catalog.
func toShadowApply(
	scan *models.ShadowScan, c *models.ShadowConnection, out *sa.Result, startedAt, now time.Time, complete bool, log *slog.Logger,
) repositories.ShadowConnectionApply {
	in := repositories.ShadowConnectionApply{
		OUID: scan.OUID, ConnectionID: c.ID, ScanID: scan.ID, ScanStartedAt: startedAt, Complete: complete,
	}
	spec, _ := sa.Provider(c.Provider)
	for _, f := range out.Findings {
		if f == nil || strings.TrimSpace(f.ExternalID) == "" || !validShadowKind(spec.SourceHost, f.Kind) {
			continue
		}
		fi := repositories.ShadowFindingInput{
			Finding: models.ShadowFinding{
				Provider:          c.Provider,
				Kind:              f.Kind,
				ExternalID:        sa.Truncate(f.ExternalID, 1024),
				DisplayName:       firstNonBlank(sa.SanitizeName(f.DisplayName), sa.SanitizeName(f.ExternalID)),
				Scope:             sa.NormaliseScope(c.Provider, c.Config.Organization, f.Scope),
				State:             sa.Truncate(f.State, 64),
				OwnerHint:         sa.MinimiseOwnerHint(f.OwnerHint),
				Attributes:        sa.SanitizeFindingAttributes(f.Kind, f.Attributes),
				ProviderCreatedAt: f.ProviderCreatedAt,
			},
		}
		for _, sig := range f.Signals {
			d, ok := sa.Def(sig.Code)
			if !ok || d.Provider != c.Provider {
				log.Warn("Dropping evidence unknown to the platform", "provider", c.Provider, "code", sig.Code)
				continue
			}
			fi.Signals = append(fi.Signals, models.ShadowFindingSignal{
				Code:       d.Code,
				Source:     sa.Truncate(firstNonBlank(sig.Source, "scan"), 200),
				Observed:   sanitizeObserved(sig.Observed),
				DetectedAt: now,
			})
		}
		if len(fi.Signals) == 0 {
			// Every finding is an agent a platform listing or the source code
			// scan returned; one without that evidence is not stored.
			continue
		}
		in.Findings = append(in.Findings, fi)
	}
	return in
}

// validShadowKind reports whether a finding kind fits its platform: a source
// repository host finds code agents only, an agent platform lists platform
// agents and runtimes.
func validShadowKind(sourceHost bool, kind string) bool {
	if sourceHost {
		return kind == models.ShadowKindCodeAgent
	}
	return kind == models.ShadowKindPlatformAgent || kind == models.ShadowKindRuntime
}

// sanitizeObserved keeps counts, flags and short labels only.
func sanitizeObserved(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		if len(out) == 20 {
			break
		}
		k = sa.Truncate(k, 64)
		switch x := v.(type) {
		case int, int32, int64, bool:
			out[k] = x
		case float64:
			if f := finiteOrNil(&x); f != nil {
				out[k] = *f
			}
		case float32:
			f64 := float64(x)
			if f := finiteOrNil(&f64); f != nil {
				out[k] = *f
			}
		case string:
			if len(x) <= 64 {
				out[k] = sa.ScrubText(x)
			}
		}
	}
	return out
}

func finiteOrNil(f *float64) *float64 {
	if f == nil || *f != *f || *f > 1e15 || *f < -1e15 {
		return nil
	}
	return f
}

// ---- correlation across connections ----

// correlate links agents of different connections that may be the same
// agent: a Foundry external agent and a same-named agent found elsewhere
// (Foundry stores no endpoint for external agents, so a name match is only a
// "possible duplicate", never merged).
func (s *shadowAgentScanner) correlate(ctx context.Context, ouID string) error {
	return correlateShadowOrg(ctx, s.repo, ouID, s.now().UTC())
}

// correlateShadowOrg recomputes the org's cross-connection relations, after a
// scan or a source code scan publish.
func correlateShadowOrg(ctx context.Context, repo repositories.ShadowAgentRepository, ouID string, now time.Time) error {
	findings, err := repo.ListOrgFindings(ctx, ouID)
	if err != nil {
		return fmt.Errorf("listing findings: %w", err)
	}
	relations, signals := CorrelateShadowFindings(findings, now)
	return repo.ApplyCorrelation(ctx, ouID, relations, signals)
}

// CorrelateShadowFindings computes cross-connection relations and the
// evidence they raise.
func CorrelateShadowFindings(
	findings []models.ShadowFinding, now time.Time,
) (map[uuid.UUID][]models.ShadowFindingRelation, map[uuid.UUID][]models.ShadowFindingSignal) {
	relations := map[uuid.UUID][]models.ShadowFindingRelation{}
	signals := map[uuid.UUID][]models.ShadowFindingSignal{}
	addSignal := func(id uuid.UUID, code string, observed map[string]any) {
		d, _ := sa.Def(code)
		for _, existing := range signals[id] {
			if existing.Code == code {
				return
			}
		}
		signals[id] = append(signals[id], models.ShadowFindingSignal{
			Code: d.Code, Source: repositories.ShadowCorrelationSource, Observed: observed, DetectedAt: now,
		})
	}

	// Foundry external agents: possible duplicates by normalized name.
	byName := map[string][]*models.ShadowFinding{}
	for i := range findings {
		f := &findings[i]
		// Code agents are named after code, not an endpoint, so they are not
		// matched against Foundry external agents.
		if f.Provider == models.ShadowProviderFoundry || f.Kind == models.ShadowKindCodeAgent {
			continue
		}
		if n := normalizeShadowName(f.DisplayName); n != "" {
			byName[n] = append(byName[n], f)
		}
	}
	for i := range findings {
		f := &findings[i]
		if f.Provider != models.ShadowProviderFoundry {
			continue
		}
		if kind, _ := f.Attributes["agentKind"].(string); kind != "external" {
			continue
		}
		matches := byName[normalizeShadowName(f.DisplayName)]
		for _, m := range matches {
			relations[f.ID] = append(relations[f.ID], models.ShadowFindingRelation{
				FindingID: m.ID.String(), Relation: "possible_duplicate", Reason: "same name; Foundry stores no endpoint for external agents",
			})
			relations[m.ID] = append(relations[m.ID], models.ShadowFindingRelation{
				FindingID: f.ID.String(), Relation: "possible_duplicate", Reason: "registered in Foundry as an external agent with the same name",
			})
		}
		if len(matches) > 0 {
			addSignal(f.ID, sa.SigFoundryPossibleDupOf, map[string]any{"matches": len(matches)})
		}
	}
	return relations, signals
}

// normalizeShadowName lower-cases a name and keeps letters and digits only.
func normalizeShadowName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// firstNonBlank returns the first value that is not empty or only whitespace, or "".
func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
