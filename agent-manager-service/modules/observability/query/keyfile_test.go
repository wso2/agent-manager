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
	"crypto/rand"
	"crypto/rsa"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
)

// lockedBuffer takes logs from a goroutine while the test reads them.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// keysSession is a fake core and its session, logging into the returned buffer.
func keysSession(t *testing.T) (*fakeCore, *Session, *lockedBuffer) {
	t.Helper()
	f, s, _ := newFakeCore(t)
	logs := &lockedBuffer{}
	s.log = slog.New(slog.NewJSONHandler(logs, nil))
	return f, s, logs
}

// serve sets what the fake core's keys endpoint answers and, when not nil,
// the endpoints its heartbeat names.
func (f *fakeCore) serve(keys []byte, endpoints map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys, f.endpoints = keys, endpoints
}

// readFile is the file at path, failing the test if it can't be read.
func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// verifies reports whether keys accept a read token signed by s.
func verifies(t *testing.T, keys *Keys, s querytest.Signer) bool {
	t.Helper()
	_, err := keys.verify(s.Sign(t, readToken("acme", "shop", "bot")), testNow)
	return err == nil
}

// TestKeyFetchReplacesTheKeysFile: a new key set replaces the file by rename,
// as served and mode 0644, and the keys in use; the same set again leaves
// the file alone.
func TestKeyFetchReplacesTheKeysFile(t *testing.T) {
	old, rotated := querytest.NewSigner(t, "k1"), querytest.NewSigner(t, "k2")
	f, s, logs := keysSession(t)
	keys, path := loadKeys(t, old)
	ctx := context.Background()
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	kf := NewKeyFetcher(s, keys, s.log)
	served := querytest.KeySet(t, old, rotated)
	f.serve(served, nil)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	kf.Fetch(ctx)
	if got := readFile(t, path); !bytes.Equal(got, served) {
		t.Errorf("keys file = %s, want the set as served", got)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode().Perm() != 0o644 {
		t.Errorf("keys file mode = %v, want 0644", after.Mode().Perm())
	}
	if os.SameFile(before, after) {
		t.Error("the keys file was written in place, not replaced")
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("the keys folder holds %d files, want only the keys file", len(entries))
	}
	if !verifies(t, keys, rotated) {
		t.Error("the rotated key isn't in use")
	}

	fetched := time.Now().Add(time.Hour)
	kf.now = func() time.Time { return fetched }
	kf.Fetch(ctx)
	again, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(after, again) || !again.ModTime().Equal(after.ModTime()) {
		t.Error("the same key set rewrote the keys file")
	}
	if !keys.checkedAt().Equal(fetched) {
		t.Errorf("checked at %v, want the unchanged fetch's time %v", keys.checkedAt(), fetched)
	}
	if n := strings.Count(logs.String(), "wrote amp-api's public keys to the keys file"); n != 1 {
		t.Errorf("logged %d writes, want 1:\n%s", n, logs.String())
	}
}

// TestKeyFetchKeepsTheLastGoodKeys: each kind of failure keeps the file and
// the keys in use, and is logged once however often it repeats; the next good
// fetch is logged once too.
func TestKeyFetchKeepsTheLastGoodKeys(t *testing.T) {
	old, rotated := querytest.NewSigner(t, "k1"), querytest.NewSigner(t, "k2")
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		breakIt func(t *testing.T, f *fakeCore, keys *Keys, served []byte)
		want    string
	}{
		"module inactive": {func(_ *testing.T, f *fakeCore, _ *Keys, _ []byte) { f.set(http.StatusOK, http.StatusUnauthorized) }, "amp-api refused the public key fetch"},
		"an older amp-api": {func(_ *testing.T, f *fakeCore, _ *Keys, served []byte) {
			f.serve(served, map[string]string{obsproto.EndpointReport: f.srv.URL + "/report"})
		}, "upgrade amp-api"},
		"amp-api unreachable": {func(_ *testing.T, f *fakeCore, _ *Keys, served []byte) {
			f.serve(served, map[string]string{obsproto.EndpointKeys: "https://127.0.0.1:1/keys"})
		}, "fetching amp-api's public keys failed"},
		"an error answer": {func(_ *testing.T, f *fakeCore, _ *Keys, _ []byte) {
			f.set(http.StatusOK, http.StatusServiceUnavailable)
		}, "fetching amp-api's public keys failed"},
		"not JSON": {func(_ *testing.T, f *fakeCore, _ *Keys, _ []byte) { f.serve([]byte("secret-body"), nil) }, "fetching amp-api's public keys failed"},
		"no key":   {func(_ *testing.T, f *fakeCore, _ *Keys, _ []byte) { f.serve([]byte(`{"keys":[]}`), nil) }, "hold no good key set"},
		"a 1024-bit key": {func(t *testing.T, f *fakeCore, _ *Keys, _ []byte) {
			f.serve(querytest.KeySet(t, querytest.Signer{Kid: "k2", Key: small}), nil)
		}, "hold no good key set"},
		// A file where the keys folder should be can't be written, even by root.
		"an unwritable folder": {func(_ *testing.T, _ *fakeCore, keys *Keys, _ []byte) {
			keys.path = filepath.Join(keys.path, "jwks.json")
		}, "writing the keys file failed"},
	} {
		t.Run(name, func(t *testing.T) {
			f, s, logs := keysSession(t)
			keys, path := loadKeys(t, old)
			good := readFile(t, path)
			checked := keys.checkedAt()
			kf := NewKeyFetcher(s, keys, s.log)
			ctx := context.Background()
			served := querytest.KeySet(t, old, rotated)
			f.serve(served, nil)
			tc.breakIt(t, f, keys, served)
			for range 3 {
				_ = s.beat(ctx)
				kf.Fetch(ctx)
			}
			if got := readFile(t, path); !bytes.Equal(got, good) {
				t.Errorf("keys file = %s, want the last good one kept", got)
			}
			if !verifies(t, keys, old) || verifies(t, keys, rotated) {
				t.Error("the keys in use changed")
			}
			if !keys.checkedAt().Equal(checked) {
				t.Error("a failed fetch counted as a good one")
			}
			if n := strings.Count(logs.String(), tc.want); n != 1 {
				t.Errorf("logged %q %d times, want once:\n%s", tc.want, n, logs.String())
			}
			if strings.Contains(logs.String(), "secret-body") {
				t.Error("logged what amp-api answered")
			}

			f.set(http.StatusOK, http.StatusOK)
			f.serve(served, nil)
			keys.path = path
			for range 2 {
				if err := s.beat(ctx); err != nil {
					t.Fatal(err)
				}
				kf.Fetch(ctx)
			}
			if !verifies(t, keys, rotated) || !bytes.Equal(readFile(t, path), served) {
				t.Error("a good fetch after the failure didn't replace the keys")
			}
			if n := strings.Count(logs.String(), "fetching amp-api's public keys again"); n != 1 {
				t.Errorf("logged the recovery %d times, want once:\n%s", n, logs.String())
			}
		})
	}
}

// TestStartServesAtOnceFromAGoodFile: with amp-api down, a good keys file is
// enough to serve, and stays as it was.
func TestStartServesAtOnceFromAGoodFile(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	f, s, _ := keysSession(t)
	f.srv.Close()
	_, path := loadKeys(t, core)
	good := readFile(t, path)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *Keys, 1)
	go func() {
		keys, _ := s.Start(ctx, path)
		done <- keys
	}()
	select {
	case keys := <-done:
		if keys == nil || !verifies(t, keys, core) {
			t.Fatal("the file's keys aren't in use")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start waited for amp-api with a good keys file")
	}
	if !bytes.Equal(readFile(t, path), good) {
		t.Error("the keys file changed")
	}
}

// TestStartWaitsForTheFirstGoodKeys: with no keys file, Start returns only
// once amp-api's keys are fetched into it, and not at all if ctx ends first.
func TestStartWaitsForTheFirstGoodKeys(t *testing.T) {
	core := querytest.NewSigner(t, "k1")
	f, s, logs := keysSession(t)
	f.set(http.StatusUnauthorized, http.StatusOK)
	served := querytest.KeySet(t, core)
	f.serve(served, nil)
	path := filepath.Join(t.TempDir(), "jwks.json")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *Keys, 1)
	go func() {
		keys, _ := s.Start(ctx, path)
		done <- keys
	}()
	select {
	case <-done:
		t.Fatal("Start returned with no keys")
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a keys file was written while amp-api refused heartbeats")
	}
	if !strings.Contains(logs.String(), "waiting for amp-api's public keys before serving") {
		t.Errorf("no line saying it waits:\n%s", logs.String())
	}

	f.set(http.StatusOK, http.StatusOK)
	select {
	case keys := <-done:
		if keys == nil || !verifies(t, keys, core) {
			t.Fatal("the fetched keys aren't in use")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Start didn't return once amp-api answered")
	}
	if got := readFile(t, path); !bytes.Equal(got, served) {
		t.Errorf("keys file = %s, want the set as served", got)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("keys file: %v, %v; want mode 0644", info, err)
	}

	_, s2, _ := keysSession(t)
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if keys, ok := s2.Start(ctx2, filepath.Join(t.TempDir(), "jwks.json")); ok || keys != nil {
		t.Error("Start with ctx ended = ok, want not")
	}
}
