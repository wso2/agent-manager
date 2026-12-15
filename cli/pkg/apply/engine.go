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

package apply

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// Action is what happened (or, in a dry run, would happen) to one document.
type Action string

// Row actions. A dry run reports the actions it would take; Report.DryRun
// says so.
const (
	// Created: the resource did not exist and was created.
	Created Action = "created"
	// Updated: the resource existed with different fields and was changed.
	Updated Action = "updated"
	// Unchanged: the resource already matches the document.
	Unchanged Action = "unchanged"
	// Deleted: the resource was removed.
	Deleted Action = "deleted"
	// Absent: a delete found nothing to remove.
	Absent Action = "absent"
	// Kept: a delete deliberately left the resource in place.
	Kept Action = "kept"
	// Failed: the request, or the wait for it to settle, failed.
	Failed Action = "failed"
)

// Change is a handler's plan for one document. Before Apply, Created and
// Updated mean "would be"; State carries whatever Apply needs (such as the
// existing resource) so it does not re-read it.
type Change struct {
	Action Action
	Fields []string
	State  any
}

// KeyOut is a secret the API returns only once, such as a new API key. The
// engine collects it so the command can print it once, apart from the rows.
type KeyOut struct {
	Kind, Owner, Name, Value string
}

// Result is the outcome of a successful write.
type Result struct {
	Detail string
	Key    *KeyOut
	// Removed lists the configs a config Set deleted, in order. It is set
	// with an error too, for the ones deleted before the failure.
	Removed []string
}

// Settled reports whether an asynchronous change (such as a deployment) has
// finished. Failed implies the change will not complete. While not Done,
// Detail may say what is still awaited; a wait that times out reports it.
type Settled struct {
	Done, Failed bool
	Detail       string
}

// Handler applies one document kind. Keeping the API calls behind this
// interface lets the engine own ordering, dry runs, error policy and waiting
// for every kind in one place.
type Handler interface {
	Kind() string
	// Plan reads the current state and decides what Apply would do. resend
	// forces a write even when nothing differs (to re-send secrets).
	Plan(ctx context.Context, d Doc, resend bool) (Change, error)
	// Apply performs the write described by c.
	Apply(ctx context.Context, d Doc, c Change) (Result, error)
	// Delete removes the document's resource, or reports what it would do.
	Delete(ctx context.Context, d Doc, dryRun bool) (Action, error)
	// Settle polls whether a written document has finished taking effect.
	Settle(ctx context.Context, d Doc) (Settled, error)
}

// Registry maps a document kind to its handler.
type Registry map[string]Handler

// Row is one line of the report.
type Row struct {
	Kind, Name, Project, Owner string
	Action                     Action
	Detail                     string
	Err                        error
	// removed holds the config names a config Set row deletes, until
	// foldConfigSetRows turns them into config rows.
	removed []string
}

// Options tunes a run.
type Options struct {
	// DryRun plans without writing.
	DryRun bool
	// ContinueOnError keeps going after a failed document. A disabled AI
	// Gateway still stops the run, since every later request would fail too.
	ContinueOnError bool
	// Resend writes even unchanged documents.
	Resend bool
	// Wait polls Settle for written documents until done or WaitTimeout.
	Wait bool
	// WaitTimeout bounds Wait; zero means bounded only by the context.
	WaitTimeout time.Duration
	// Poll is the Settle interval; zero means two seconds.
	Poll time.Duration
}

// Report is the outcome of a run. Rows follow the apply order (dependencies
// first, see Sort), or its reverse for a delete; not the order in the files.
type Report struct {
	Rows []Row
	Keys []KeyOut
	// DryRun marks a report of what a dry run would do: nothing was written.
	DryRun bool
}

// Failed reports whether any row failed, so the command can exit non-zero.
func (r Report) Failed() bool {
	for _, row := range r.Rows {
		if row.Action == Failed {
			return true
		}
	}
	return false
}

const gatewayDisabled = "AI Gateway is disabled"

// SecretNotCompared is the detail of an unchanged row whose document sets a
// write-only secret: the server redacts it, so a rotated value looks
// unchanged and is not sent.
const SecretNotCompared = "secret not compared; use --resend to send it"

func baseRow(d Doc) Row {
	return Row{Kind: d.Kind, Name: d.Name, Project: d.Project, Owner: d.Owner}
}

// failRow builds the Failed row for err and reports whether the run must stop
// regardless of ContinueOnError (the gateway module is off).
func failRow(d Doc, err error, secrets []string) (Row, bool) {
	err = redact(err, secrets)
	row := baseRow(d)
	row.Action = Failed
	row.Err = err
	row.Detail = err.Error()
	var ce clierr.CLIError
	if errors.As(err, &ce) {
		row.Detail = MessageWithReason(ce)
		if ce.Code == clierr.FeatureUnavailable {
			row.Detail = gatewayDisabled
			return row, true
		}
	}
	return row, false
}

// MessageWithReason is the server's message followed by its reason, which
// often holds the actual cause ("Bad request: invalid URL: ..."). A reason
// that is empty or already in the message is not repeated.
func MessageWithReason(ce clierr.CLIError) string {
	if ce.Reason == nil || *ce.Reason == "" || strings.Contains(ce.Message, *ce.Reason) {
		return ce.Message
	}
	if ce.Message == "" {
		return *ce.Reason
	}
	return ce.Message + ": " + *ce.Reason
}

// scrub is what a secret is replaced with in reported errors.
const scrub = "***"

// redact returns err with every secret replaced, so a server that echoes a
// submitted credential back in its message cannot put it in the report. A
// clierr.CLIError keeps its type and code, which the engine and the command
// still branch on.
func redact(err error, secrets []string) error {
	if err == nil || len(secrets) == 0 {
		return err
	}
	clean := func(s string) string { return scrubText(s, secrets) }
	var ce clierr.CLIError
	if errors.As(err, &ce) {
		ce.Message = clean(ce.Message)
		if ce.Reason != nil {
			r := clean(*ce.Reason)
			ce.Reason = &r
		}
		if len(ce.AdditionalData) > 0 {
			data := make(map[string]any, len(ce.AdditionalData))
			for k, v := range ce.AdditionalData {
				if str, ok := v.(string); ok {
					v = clean(str)
				}
				data[k] = v
			}
			ce.AdditionalData = data
		}
		return ce
	}
	if msg := err.Error(); clean(msg) != msg {
		return errors.New(clean(msg))
	}
	return err
}

// scrubText replaces every secret in s, longest first so a secret that is a
// substring of another cannot leave the longer one partly visible.
func scrubText(s string, secrets []string) string {
	sorted := append([]string(nil), secrets...)
	sort.SliceStable(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) })
	for _, sec := range sorted {
		if sec != "" {
			s = strings.ReplaceAll(s, sec, scrub)
		}
	}
	return s
}

// secretsOf collects every substituted value across docs. An Agent's expanded
// documents carry none of their own, so the union covers them.
func secretsOf(docs []Doc) []string {
	var out []string
	for _, d := range docs {
		out = append(out, d.Secrets...)
	}
	return out
}

// ScrubError replaces every value substituted into docs with *** in err, for
// errors raised outside the engine (expanding and validating the documents),
// which may quote a substituted name.
func ScrubError(err error, docs []Doc) error {
	return redact(err, secretsOf(docs))
}

func handlerFor(reg Registry, d Doc) (Handler, error) {
	h, ok := reg[d.Kind]
	if !ok || h == nil {
		return nil, fmt.Errorf("no handler for kind %s", d.Kind)
	}
	return h, nil
}

// Apply plans and writes docs in dependency order. It stops at the first
// failure unless ContinueOnError is set. Documents after a stop get no row.
// A disabled AI Gateway also skips the wait: every poll would fail the same
// way, so the rows already written keep what their write reported.
func Apply(ctx context.Context, docs []Doc, reg Registry, o Options) Report {
	rep := Report{DryRun: o.DryRun}
	written := map[int]Doc{} // row index -> doc, for Wait
	secrets := secretsOf(docs)
	halted := false
	var rowDocs []Doc
	for _, d := range Sort(docs) {
		row, stop := applyOne(ctx, d, reg, o, &rep, len(rep.Rows), written, secrets)
		rep.Rows = append(rep.Rows, row)
		rowDocs = append(rowDocs, d)
		if row.Action == Failed && (stop || !o.ContinueOnError) {
			halted = stop
			break
		}
	}
	if o.Wait && !o.DryRun && !halted && len(written) > 0 {
		waitSettled(ctx, reg, o, &rep, written, secrets)
	}
	addNotes(rep.Rows, rowDocs)
	rep.Rows = foldConfigSetRows(rep.Rows)
	return rep
}

// setItemKinds maps each config Set kind to the kind of config it deletes.
var setItemKinds = map[string]struct{ kind, what string }{
	KindAgentModelConfigSet: {KindAgentModelConfig, "model configs"},
	KindAgentMcpConfigSet:   {KindAgentMcpConfig, "MCP configs"},
}

// foldConfigSetRows replaces the rows of the internal config Set documents,
// whose kinds appear in no file and no server API. A Set that deletes
// configs becomes one config row per deleted name; a failed Set becomes a
// failed row of its Agent; any other Set row is dropped, since it did
// nothing worth showing. A failed Set first shows the configs it deleted
// before the failure.
func foldConfigSetRows(rows []Row) []Row {
	out := make([]Row, 0, len(rows))
	for _, r := range rows {
		set, ok := setItemKinds[r.Kind]
		if !ok {
			out = append(out, r)
			continue
		}
		switch r.Action {
		case Failed:
			for _, name := range r.removed {
				out = append(out, Row{Kind: set.kind, Name: name, Project: r.Project, Owner: r.Owner, Action: Deleted})
			}
			r.Detail = "removing " + set.what + " not in the file: " + r.Detail
			r.Kind, r.Name = KindAgent, r.Owner
			out = append(out, r)
		case Updated:
			for _, name := range r.removed {
				out = append(out, Row{Kind: set.kind, Name: name, Project: r.Project, Owner: r.Owner, Action: Deleted})
			}
		}
	}
	return out
}

// addNotes appends each document's Note to its row last, so a detail set
// while writing or waiting does not replace it.
func addNotes(rows []Row, rowDocs []Doc) {
	for i, d := range rowDocs {
		if d.Note == "" {
			continue
		}
		if rows[i].Detail == "" {
			rows[i].Detail = d.Note
		} else {
			rows[i].Detail += "; " + d.Note
		}
	}
}

func applyOne(ctx context.Context, d Doc, reg Registry, o Options, rep *Report, idx int, written map[int]Doc, secrets []string) (Row, bool) {
	h, err := handlerFor(reg, d)
	if err != nil {
		return failRow(d, err, secrets)
	}
	c, err := h.Plan(ctx, d, o.Resend)
	if err != nil {
		return failRow(d, err, secrets)
	}
	row := baseRow(d)
	row.Action = c.Action
	row.Detail = strings.Join(c.Fields, ", ")
	if _, ok := setItemKinds[d.Kind]; ok {
		row.removed = c.Fields
	}
	if c.Action == Unchanged && !o.Resend && HasWriteOnlySecret(d.Body) {
		row.Detail = SecretNotCompared
	}
	if c.Action != Created && c.Action != Updated {
		return row, false
	}
	if o.DryRun {
		return row, false
	}
	res, err := h.Apply(ctx, d, c)
	if _, ok := setItemKinds[d.Kind]; ok {
		// Apply lists the configs again, so report what it deleted rather
		// than what the plan saw.
		row.removed = res.Removed
	}
	if err != nil {
		fr, stop := failRow(d, err, secrets)
		fr.removed = res.Removed
		return fr, stop
	}
	if res.Detail != "" {
		row.Detail = res.Detail
	}
	if res.Key != nil {
		rep.Keys = append(rep.Keys, *res.Key)
	}
	written[idx] = d
	return row, false
}

// waitSettled polls Settle for each written document until all settle, the
// wait times out, ctx ends, or the AI Gateway turns out to be disabled. The
// timeout is a deadline on the context passed to Settle, so one stalled
// request cannot outlast it, and it is checked before each call. A Settle
// that reports Done is kept even if the deadline passed while it ran.
func waitSettled(ctx context.Context, reg Registry, o Options, rep *Report, pending map[int]Doc, secrets []string) {
	poll := o.Poll
	if poll <= 0 {
		poll = 2 * time.Second
	}
	waitCtx := ctx
	if o.WaitTimeout > 0 {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, o.WaitTimeout)
		defer cancel()
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	awaiting := map[int]string{} // row index -> what its last Settle awaited
	for {
		for _, idx := range pendingOrder(pending) {
			if waitCtx.Err() != nil {
				failWaitEnded(ctx, rep, pending, awaiting, secrets)
				return
			}
			d := pending[idx]
			h, err := handlerFor(reg, d)
			if err != nil {
				failSettled(rep, idx, d, err, secrets)
				delete(pending, idx)
				continue
			}
			s, err := h.Settle(waitCtx, d)
			switch {
			case err != nil && waitCtx.Err() != nil:
				failWaitEnded(ctx, rep, pending, awaiting, secrets)
				return
			case err != nil:
				stop := failSettled(rep, idx, d, err, secrets)
				delete(pending, idx)
				if stop {
					return
				}
			case s.Failed:
				markFailed(rep, idx, scrubText(s.Detail, secrets), nil)
				delete(pending, idx)
			case s.Done:
				if s.Detail != "" {
					rep.Rows[idx].Detail = s.Detail
				}
				delete(pending, idx)
			default:
				awaiting[idx] = s.Detail
			}
		}
		if len(pending) == 0 {
			return
		}
		select {
		case <-ticker.C:
		case <-waitCtx.Done():
			failWaitEnded(ctx, rep, pending, awaiting, secrets)
			return
		}
	}
}

// pendingOrder lists the pending row indexes in report order, so polling is
// deterministic.
func pendingOrder(pending map[int]Doc) []int {
	out := make([]int, 0, len(pending))
	for idx := range pending {
		out = append(out, idx)
	}
	sort.Ints(out)
	return out
}

// failWaitEnded fails every pending row once the wait is over: the caller's
// ctx ended, or else the wait timeout passed. A row whose last Settle said
// what it awaited keeps that in its detail.
func failWaitEnded(ctx context.Context, rep *Report, pending map[int]Doc, awaiting map[int]string, secrets []string) {
	detail := "timed out waiting to settle"
	if err := ctx.Err(); err != nil {
		detail = "stopped waiting to settle: " + err.Error()
	}
	for idx := range pending {
		d := detail
		if a := awaiting[idx]; a != "" {
			d += ": " + scrubText(a, secrets)
		}
		markFailed(rep, idx, d, nil)
	}
}

// failSettled marks a row failed from a Settle error the way a failed write
// is reported, so a disabled gateway reads the same in both. It reports
// whether polling must stop (the gateway module is off).
func failSettled(rep *Report, idx int, d Doc, err error, secrets []string) bool {
	row, stop := failRow(d, err, secrets)
	markFailed(rep, idx, row.Detail, row.Err)
	return stop
}

func markFailed(rep *Report, idx int, detail string, err error) {
	rep.Rows[idx].Action = Failed
	rep.Rows[idx].Detail = detail
	rep.Rows[idx].Err = err
}

// Delete removes docs in reverse dependency order so dependents go before
// what they depend on. Error policy matches Apply.
func Delete(ctx context.Context, docs []Doc, reg Registry, o Options) Report {
	rep := Report{DryRun: o.DryRun}
	sorted := Sort(docs)
	secrets := secretsOf(docs)
	var rowDocs []Doc
	for i := len(sorted) - 1; i >= 0; i-- {
		d := sorted[i]
		rowDocs = append(rowDocs, d)
		h, err := handlerFor(reg, d)
		var act Action
		if err == nil {
			act, err = h.Delete(ctx, d, o.DryRun)
		}
		if err != nil {
			row, stop := failRow(d, err, secrets)
			rep.Rows = append(rep.Rows, row)
			if stop || !o.ContinueOnError {
				break
			}
			continue
		}
		row := baseRow(d)
		row.Action = act
		rep.Rows = append(rep.Rows, row)
	}
	addNotes(rep.Rows, rowDocs)
	rep.Rows = foldConfigSetRows(rep.Rows)
	return rep
}
