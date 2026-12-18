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

package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// Orgs are the organizations this plane serves, as amp-api last said: every one for the shared plane, a list for a
// plane an organization connected. Until amp-api has said, or a kept list is read, it serves none.
type Orgs struct {
	file string
	log  *slog.Logger

	mu    sync.RWMutex
	known bool
	all   bool
	orgs  map[string]bool
	// seq is the number of the message, or the full copy, the list was last set from.
	seq int64
	// copySeq is the message number of the full copy arriving now; copied is set once it held a list.
	copySeq int64
	copied  bool
}

// keptOrgs is the list as its file keeps it.
type keptOrgs struct {
	Seq  int64    `json:"seq"`
	All  bool     `json:"all,omitempty"`
	Orgs []string `json:"orgs,omitempty"`
}

// LoadOrgs reads the list kept in file, if there is one.
func LoadOrgs(file string, log *slog.Logger) (*Orgs, error) {
	o := &Orgs{file: file, log: log, orgs: map[string]bool{}}
	b, err := os.ReadFile(o.file)
	if errors.Is(err, fs.ErrNotExist) {
		return o, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the organizations the plane serves: %w", err)
	}
	var kept keptOrgs
	if err := json.Unmarshal(b, &kept); err != nil {
		return nil, fmt.Errorf("the file %s is not a list of organizations", o.file)
	}
	o.set(kept.Seq, obsproto.PlaneOrgs{All: kept.All, Orgs: kept.Orgs})
	return o, nil
}

// Known reports whether the plane knows which organizations it serves.
func (o *Orgs) Known() bool {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.known
}

// Serves reports whether the plane serves org; organization IDs are compared in lower case.
func (o *Orgs) Serves(org string) bool {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.known && org != "" && (o.all || o.orgs[strings.ToLower(org)])
}

// BeginCopy starts a full copy read at message number seq.
func (o *Orgs) BeginCopy(_ context.Context, seq int64) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.copySeq, o.copied = seq, false
	return nil
}

// CopyPiece takes the list from amp-api's full copy and keeps it at once, so the settings after it see it.
func (o *Orgs) CopyPiece(_ context.Context, piece json.RawMessage) error {
	var list obsproto.PlaneOrgs
	if len(piece) == 0 || json.Unmarshal(piece, &list) != nil {
		return errors.New("the full copy holds no list of organizations")
	}
	o.mu.Lock()
	seq := o.copySeq
	o.copied = true
	o.mu.Unlock()
	return o.keep(seq, list)
}

// EndCopy refuses a full copy that held no list of organizations.
func (o *Orgs) EndCopy(context.Context) error {
	o.mu.RLock()
	defer o.mu.RUnlock()
	if !o.copied {
		return errors.New("the full copy holds no list of organizations")
	}
	return nil
}

// Changed handles a plane.orgs message: a list newer than the one the plane holds replaces it and is kept.
func (o *Orgs) Changed(_ context.Context, msg obsproto.Message) error {
	var list obsproto.PlaneOrgs
	if err := json.Unmarshal(msg.Body, &list); err != nil {
		return errors.New("a plane.orgs message that is no list of organizations")
	}
	o.mu.RLock()
	older := msg.Seq <= o.seq
	o.mu.RUnlock()
	if older {
		return nil
	}
	return o.keep(msg.Seq, list)
}

// keep holds the list and writes it to its file; a list that can't be written is held all the same, until a restart.
func (o *Orgs) keep(seq int64, list obsproto.PlaneOrgs) error {
	kept := keptOrgs{Seq: seq, All: list.All}
	for _, org := range list.Orgs {
		kept.Orgs = append(kept.Orgs, strings.ToLower(org))
	}
	b, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	if err := replaceFile(o.file, b); err != nil {
		o.log.Warn("observability-controller: the organizations the plane serves can't be kept on disk; they are held in memory, and after a restart reads wait for amp-api",
			"file", o.file, "error", err)
	}
	o.set(seq, list)
	return nil
}

// set holds the list read at seq.
func (o *Orgs) set(seq int64, list obsproto.PlaneOrgs) {
	orgs := make(map[string]bool, len(list.Orgs))
	for _, org := range list.Orgs {
		orgs[strings.ToLower(org)] = true
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.known, o.all, o.orgs, o.seq = true, list.All, orgs, seq
}

// replaceFile writes data to path through a temporary file, readable by its owner only, so no reader sees half a
// file.
func replaceFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
