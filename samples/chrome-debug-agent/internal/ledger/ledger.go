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

// Package ledger is the append-only action ledger. Every proposed action is
// recorded before it runs; if a record cannot be written, the action does not
// run. Rows are hash-chained per session so edits and deletions are visible.
//
// This build writes a local JSON Lines file (build step 1). Build step 3
// moves the same records to Postgres with an INSERT-only role and external
// anchoring of the chain heads.
package ledger

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"time"
	"unicode/utf8"
)

// Phase is the stage of an action a record describes.
type Phase string

const (
	Proposed       Phase = "PROPOSED"
	Decided        Phase = "DECIDED"
	Completed      Phase = "COMPLETED"
	OutcomeUnknown Phase = "OUTCOME_UNKNOWN"
	SessionEvent   Phase = "SESSION"
)

// Record is one ledger row. It holds no screenshots and no page text: only
// element labels (trimmed), URLs without query or fragment, decisions and
// evidence hashes.
type Record struct {
	Seq        int64     `json:"seq"`
	Time       time.Time `json:"time"`
	SessionID  string    `json:"session_id"`
	ActionID   string    `json:"action_id,omitempty"`
	Phase      Phase     `json:"phase"`
	User       string    `json:"user,omitempty"`
	AgentID    string    `json:"agent_id,omitempty"`
	Env        string    `json:"env,omitempty"`
	Mode       string    `json:"mode,omitempty"`
	Tool       string    `json:"tool,omitempty"`
	Element    string    `json:"element,omitempty"`
	URL        string    `json:"url,omitempty"`
	URLHash    string    `json:"url_sha256,omitempty"`
	Intent     string    `json:"intent,omitempty"`
	Decision   string    `json:"decision,omitempty"`
	RuleID     string    `json:"rule_id,omitempty"`
	Risk       string    `json:"risk,omitempty"`
	Result     string    `json:"result,omitempty"`
	Error      string    `json:"error,omitempty"`
	Evidence   []string  `json:"evidence_sha256,omitempty"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	PrevHash   string    `json:"prev_hash"`
	Hash       string    `json:"hash"`
}

// Ledger appends records to a file.
type Ledger struct {
	mu    sync.Mutex
	path  string
	f     *os.File
	seq   int64
	heads map[string]string // session -> last hash
	now   func() time.Time
}

// Open opens (or creates) the ledger file. Actions that were allowed but have
// no COMPLETED record (the process stopped mid-action) get an
// OUTCOME_UNKNOWN record.
func Open(path string) (*Ledger, error) {
	l := &Ledger{path: path, heads: map[string]string{}, now: time.Now}
	open := map[string]Record{} // action_id -> DECIDED(allow) record
	if f, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
		for sc.Scan() {
			var r Record
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
				f.Close()
				return nil, fmt.Errorf("ledger %s: corrupt line after seq %d: %w", path, l.seq, err)
			}
			l.seq = r.Seq
			l.heads[r.SessionID] = r.Hash
			switch {
			case r.Phase == Decided && r.Decision == "allow":
				open[r.ActionID] = r
			case r.Phase == Completed || r.Phase == OutcomeUnknown:
				delete(open, r.ActionID)
			}
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return nil, fmt.Errorf("ledger %s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	l.f = f
	for _, r := range open {
		if _, err := l.Append(Record{SessionID: r.SessionID, ActionID: r.ActionID, Phase: OutcomeUnknown,
			Tool: r.Tool, Error: "the agent stopped before recording the result"}); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// Append chains r to its session, writes it and syncs the file. The caller
// must not run the action if Append returns an error.
func (l *Ledger) Append(r Record) (Record, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	r.Seq = l.seq
	r.Time = l.now().UTC()
	r.PrevHash = l.heads[r.SessionID]
	r.Hash = ""
	r.Hash = hashOf(r)
	b, err := json.Marshal(r)
	if err != nil {
		l.seq--
		return r, err
	}
	if _, err := l.f.Write(append(b, '\n')); err != nil {
		l.seq--
		return r, fmt.Errorf("ledger write: %w", err)
	}
	if err := l.f.Sync(); err != nil {
		return r, fmt.Errorf("ledger sync: %w", err)
	}
	l.heads[r.SessionID] = r.Hash
	return r, nil
}

// Session returns the records of one session, in order.
func (l *Ledger) Session(sessionID string) ([]Record, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	all, err := readAll(l.path)
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, r := range all {
		if r.SessionID == sessionID {
			out = append(out, r)
		}
	}
	return out, nil
}

// Close closes the file.
func (l *Ledger) Close() error { return l.f.Close() }

func hashOf(r Record) string {
	r.Hash = ""
	b, _ := json.Marshal(r)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func readAll(path string) ([]Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for sc.Scan() {
		var r Record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// Verify walks every session chain in the file and returns the first break.
func Verify(path string) error {
	all, err := readAll(path)
	if err != nil {
		return err
	}
	heads := map[string]string{}
	for _, r := range all {
		if r.PrevHash != heads[r.SessionID] {
			return fmt.Errorf("seq %d: chain broken for session %s (a record was removed or reordered)", r.Seq, r.SessionID)
		}
		if hashOf(r) != r.Hash {
			return fmt.Errorf("seq %d: hash mismatch (the record was edited)", r.Seq)
		}
		heads[r.SessionID] = r.Hash
	}
	return nil
}

// RedactURL drops the query string and fragment, which often hold tokens or
// email addresses, and returns a sha256 of the full URL for correlation.
func RedactURL(raw string) (redacted, sum string) {
	if raw == "" {
		return "", ""
	}
	h := sha256.Sum256([]byte(raw))
	sum = hex.EncodeToString(h[:])
	u, err := url.Parse(raw)
	if err != nil {
		return "", sum
	}
	u.RawQuery, u.Fragment, u.RawFragment, u.User = "", "", "", nil
	return u.String(), sum
}

// Label trims an element label to 80 characters.
func Label(s string) string {
	const max = 80
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}
