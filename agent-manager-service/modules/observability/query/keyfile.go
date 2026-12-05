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
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// fetchState is where the key fetches stand; the fetcher logs each change.
type fetchState int

const (
	fetchGood fetchState = iota
	fetchNoEndpoint
	fetchRefused
	fetchFailed
	fetchInvalid
	fetchUnwritable
)

// KeyFetcher keeps the keys file the collector and observability-query read
// current with the core's public keys.
type KeyFetcher struct {
	session *Session
	keys    *Keys
	log     *slog.Logger
	now     func() time.Time
	state   fetchState
}

// NewKeyFetcher fetches the core's public keys through session into keys.
func NewKeyFetcher(session *Session, keys *Keys, log *slog.Logger) *KeyFetcher {
	return &KeyFetcher{session: session, keys: keys, log: log, now: time.Now}
}

// Start runs the session until ctx ends, fetching the core's public keys
// into the keys file at path after each heartbeat. It returns the keys once
// they hold a good set: at once from a good file, otherwise after the first
// good fetch, so a service with no keys never listens. ok is false when ctx
// ends first.
func (s *Session) Start(ctx context.Context, path string) (keys *Keys, ok bool) {
	keys, err := LoadKeys(path)
	if err != nil {
		s.log.Warn("observability-query: no good keys file yet; waiting for amp-api's public keys before serving", "error", err)
		keys = NewKeys(path)
	}
	go s.Run(ctx, NewKeyFetcher(s, keys, s.log).Fetch)
	select {
	case <-keys.Ready():
		return keys, true
	case <-ctx.Done():
		return nil, false
	}
}

// Fetch fetches the core's public keys once and, when they are a good set,
// makes them the keys file and the keys in use. Any failure keeps the last
// good keys. Run it after each heartbeat, from one goroutine.
func (f *KeyFetcher) Fetch(ctx context.Context) {
	var raw json.RawMessage
	err := f.session.Call(ctx, obsproto.EndpointKeys, struct{}{}, &raw)
	if ctx.Err() != nil {
		return
	}
	switch {
	case errors.Is(err, errNoEndpoint):
		f.enter(fetchNoEndpoint, nil)
		return
	case errors.Is(err, errStandBy):
		f.enter(fetchRefused, nil)
		return
	case err != nil:
		f.enter(fetchFailed, err)
		return
	}
	keys, err := parseKeySet(raw)
	if err != nil {
		f.enter(fetchInvalid, err)
		return
	}
	changed, err := f.keys.store(raw, keys, f.now())
	if err != nil {
		f.enter(fetchUnwritable, err)
		return
	}
	if changed {
		f.log.Info("observability-query: wrote amp-api's public keys to the keys file", "keys", len(keys))
	}
	f.enter(fetchGood, nil)
}

// enter moves to state s, logging the move; staying put logs nothing.
func (f *KeyFetcher) enter(s fetchState, err error) {
	if s == f.state {
		return
	}
	f.state = s
	const kept = "; kept the last good keys"
	switch s {
	case fetchGood:
		f.log.Info("observability-query: fetching amp-api's public keys again")
	case fetchNoEndpoint:
		f.log.Warn("observability-query: amp-api doesn't serve its public keys to observability-query: upgrade amp-api" + kept)
	case fetchRefused:
		f.log.Warn("observability-query: amp-api refused the public key fetch" + kept)
	case fetchFailed:
		f.log.Warn("observability-query: fetching amp-api's public keys failed"+kept, "error", err)
	case fetchInvalid:
		f.log.Warn("observability-query: amp-api's public keys hold no good key set"+kept, "error", err)
	case fetchUnwritable:
		f.log.Error("observability-query: writing the keys file failed"+kept, "error", err)
	}
}

// store makes raw, a good key set, the keys file and the keys in use. The
// file is replaced only when its bytes differ; changed says whether they did.
func (k *Keys) store(raw []byte, keys map[string]*rsa.PublicKey, at time.Time) (changed bool, err error) {
	if cur, err := os.ReadFile(k.path); err != nil || !bytes.Equal(cur, raw) {
		if err := replaceFile(k.path, raw); err != nil {
			return false, fmt.Errorf("keys file: %w", err)
		}
		changed = true
	}
	k.set(keys, at)
	return changed, nil
}

// replaceFile replaces path with data, mode 0644, by renaming a synced file
// from the same folder over it, so a reader sees the old file or the new one.
func replaceFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
