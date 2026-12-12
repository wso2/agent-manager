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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

// keyServer serves a key set, as amp-api serves its public keys.
type keyServer struct {
	*httptest.Server
	downloads atomic.Int32

	mu     sync.Mutex
	status int
	body   []byte
}

func newKeyServer(t *testing.T, body []byte) *keyServer {
	t.Helper()
	k := &keyServer{status: http.StatusOK, body: body}
	k.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.downloads.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
			t.Errorf("%s with Authorization %q, want a GET with no credential", r.Method, r.Header.Get("Authorization"))
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		if k.status == http.StatusFound {
			w.Header().Set("Location", k.URL+"/elsewhere")
		}
		w.WriteHeader(k.status)
		_, _ = w.Write(k.body)
	}))
	t.Cleanup(k.Close)
	return k
}

// answer sets what the key server answers.
func (k *keyServer) answer(status int, body []byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.status, k.body = status, body
}

// jsonLog logs into the returned buffer.
func jsonLog() (*slog.Logger, *lockedBuffer) {
	logs := &lockedBuffer{}
	return slog.New(slog.NewJSONHandler(logs, nil)), logs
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

// verifies reports whether keys accept a user token signed by s.
func verifies(t *testing.T, keys *Keys, s querytest.Signer) bool {
	t.Helper()
	_, err := fileLogin(keys).verify(userToken(t, s, "acme"), testNow)
	return err == nil
}

// TestKeyFetchReplacesTheKeysFile: a new key set replaces the file by rename,
// mode 0644, and the keys in use; the same keys again, in any order, leave
// the file alone.
func TestKeyFetchReplacesTheKeysFile(t *testing.T) {
	old, rotated := querytest.NewSigner(t, "k1"), querytest.NewSigner(t, "k2")
	core := newKeyServer(t, querytest.KeySet(t, rotated, old))
	log, logs := jsonLog()
	keys, path := loadKeys(t, old)
	ctx := context.Background()
	kf := newKeyFetcher("amp-api", core.URL, keysInterval, keys, log)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	kf.Fetch(ctx)
	if got, want := readFile(t, path), querytest.KeySet(t, old, rotated); !sameJSON(t, got, want) {
		t.Errorf("keys file = %s, want amp-api's keys sorted by kid: %s", got, want)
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

	core.answer(http.StatusOK, querytest.KeySet(t, old, rotated))
	fetched := time.Now().Add(time.Hour)
	kf.now = func() time.Time { return fetched }
	kf.Fetch(ctx)
	again, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(after, again) || !again.ModTime().Equal(after.ModTime()) {
		t.Error("the same keys in another order rewrote the keys file")
	}
	if !keys.checkedAt().Equal(fetched) {
		t.Errorf("checked at %v, want the unchanged download's time %v", keys.checkedAt(), fetched)
	}
	if n := strings.Count(logs.String(), "wrote amp-api's public keys to the keys file"); n != 1 {
		t.Errorf("logged %d writes, want 1:\n%s", n, logs.String())
	}
}

// sameJSON reports whether a and b hold the same JSON.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := errors.Join(json.Unmarshal(a, &x), json.Unmarshal(b, &y)); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}

// TestKeyFetchKeepsTheLastGoodKeys: each kind of failure keeps the file and
// the keys in use, and is logged once however often it repeats; the next good
// download is logged once too.
func TestKeyFetchKeepsTheLastGoodKeys(t *testing.T) {
	old, rotated := querytest.NewSigner(t, "k1"), querytest.NewSigner(t, "k2")
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	served := querytest.KeySet(t, old, rotated)
	const failed, invalid = "downloading amp-api's public keys failed", "hold no good key set"
	for name, tc := range map[string]struct {
		status  int
		body    []byte
		breakIt func(f *KeyFetcher)
		want    string
	}{
		"amp-api unreachable": {breakIt: func(f *KeyFetcher) { f.url = "http://127.0.0.1:1/jwks.json" }, want: failed},
		"an error answer":     {status: http.StatusServiceUnavailable, body: served, want: failed},
		"a redirect":          {status: http.StatusFound, body: served, want: failed},
		"over 1 MiB":          {body: append(slices.Clone(served), bytes.Repeat([]byte(" "), maxKeySetBytes)...), want: failed},
		"not JSON":            {body: []byte("secret-body"), want: invalid},
		"cut short":           {body: served[:len(served)/2], want: invalid},
		"no key":              {body: []byte(`{"keys":[]}`), want: invalid},
		"a 1024-bit key":      {body: querytest.KeySet(t, querytest.Signer{Kid: "k2", Key: small}), want: invalid},
		// A file where the keys folder should be can't be written, even by root.
		"an unwritable folder": {body: served, breakIt: func(f *KeyFetcher) {
			f.keys.path = filepath.Join(f.keys.path, "jwks.json")
		}, want: "writing the keys file failed"},
	} {
		t.Run(name, func(t *testing.T) {
			core := newKeyServer(t, tc.body)
			if tc.status != 0 {
				core.answer(tc.status, tc.body)
			}
			log, logs := jsonLog()
			keys, path := loadKeys(t, old)
			good := readFile(t, path)
			checked := keys.checkedAt()
			kf := newKeyFetcher("amp-api", core.URL, keysInterval, keys, log)
			if tc.breakIt != nil {
				tc.breakIt(kf)
			}
			ctx := context.Background()
			for range 3 {
				kf.Fetch(ctx)
			}
			if got := readFile(t, path); !bytes.Equal(got, good) {
				t.Errorf("keys file = %s, want the last good one kept", got)
			}
			if !verifies(t, keys, old) || verifies(t, keys, rotated) {
				t.Error("the keys in use changed")
			}
			if !keys.checkedAt().Equal(checked) {
				t.Error("a failed download counted as a good one")
			}
			if n := strings.Count(logs.String(), tc.want); n != 1 {
				t.Errorf("logged %q %d times, want once:\n%s", tc.want, n, logs.String())
			}
			if strings.Contains(logs.String(), "secret-body") {
				t.Error("logged what amp-api answered")
			}
			if n := core.downloads.Load(); n > 3 {
				t.Errorf("%d requests for 3 downloads; a redirect was followed", n)
			}

			core.answer(http.StatusOK, served)
			kf.url, keys.path = core.URL, path
			for range 2 {
				kf.Fetch(ctx)
			}
			if !verifies(t, keys, rotated) || !sameJSON(t, readFile(t, path), served) {
				t.Error("a good download after the failure didn't replace the keys")
			}
			if n := strings.Count(logs.String(), "downloading amp-api's public keys again"); n != 1 {
				t.Errorf("logged the recovery %d times, want once:\n%s", n, logs.String())
			}
		})
	}
}

// TestKeyFetchChecksTheCertificate: keys from an https server with an
// untrusted certificate are refused.
func TestKeyFetchChecksTheCertificate(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(querytest.KeySet(t, signer))
	}))
	t.Cleanup(srv.Close)
	log, logs := jsonLog()
	keys := NewKeys(filepath.Join(t.TempDir(), "jwks.json"))
	newKeyFetcher("amp-api", srv.URL, keysInterval, keys, log).Fetch(context.Background())
	if _, ok := keys.key("k1"); ok || !strings.Contains(logs.String(), "certificate") {
		t.Errorf("keys from an untrusted server were kept, or the certificate wasn't blamed:\n%s", logs.String())
	}
}

// TestUnknownKeyIDsDownloadNothing: tokens with made-up key IDs are refused
// from memory, without a download.
func TestUnknownKeyIDsDownloadNothing(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	core := newKeyServer(t, querytest.KeySet(t, signer))
	log, _ := jsonLog()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	keys, ok := StartKeys(ctx, core.URL, filepath.Join(t.TempDir(), "jwks.json"), nil, log)
	if !ok {
		t.Fatal("no keys")
	}
	for i := range 100 {
		made := signer
		made.Kid = fmt.Sprint("made-up-", i)
		if verifies(t, keys, made) {
			t.Fatalf("a token with key ID %s was accepted", made.Kid)
		}
	}
	if n := core.downloads.Load(); n != 1 {
		t.Errorf("%d downloads, want only the one at start", n)
	}
}

// TestStartServesAtOnceFromAGoodFile: with amp-api down, a good keys file is
// enough to serve, and stays as it was.
func TestStartServesAtOnceFromAGoodFile(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	_, path := loadKeys(t, signer)
	good := readFile(t, path)
	log, _ := jsonLog()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	keys, ok := StartKeys(ctx, "http://127.0.0.1:1/jwks.json", path, nil, log)
	if !ok {
		t.Fatal("StartKeys waited for amp-api with a good keys file")
	}
	if !verifies(t, keys, signer) {
		t.Error("the file's keys aren't in use")
	}
	if !bytes.Equal(readFile(t, path), good) {
		t.Error("the keys file changed")
	}
}

// TestStartWaitsForTheFirstGoodKeys: with no keys file, StartKeys returns only
// once amp-api's keys are downloaded into it, and not at all if ctx ends first.
func TestStartWaitsForTheFirstGoodKeys(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	core := newKeyServer(t, querytest.KeySet(t, signer))
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = w.Write(core.body)
	}))
	t.Cleanup(slow.Close)
	log, logs := jsonLog()
	path := filepath.Join(t.TempDir(), "jwks.json")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *Keys, 1)
	go func() {
		keys, _ := StartKeys(ctx, slow.URL, path, nil, log)
		done <- keys
	}()
	select {
	case <-done:
		t.Fatal("StartKeys returned with no keys")
	case <-time.After(300 * time.Millisecond):
	}
	if !strings.Contains(logs.String(), "waiting for amp-api's public keys before serving") {
		t.Errorf("no line saying it waits:\n%s", logs.String())
	}

	close(release)
	select {
	case keys := <-done:
		if keys == nil || !verifies(t, keys, signer) {
			t.Fatal("the downloaded keys aren't in use")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StartKeys didn't return once amp-api answered")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("keys file: %v, %v; want mode 0644", info, err)
	}

	ended, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if keys, ok := StartKeys(ended, core.URL, filepath.Join(t.TempDir(), "jwks.json"), nil, log); ok || keys != nil {
		t.Error("StartKeys with ctx ended = ok, want not")
	}
}

// TestAFailedDownloadIsTriedAgainSooner: an identity provider that isn't up yet
// doesn't cost a whole interval.
func TestAFailedDownloadIsTriedAgainSooner(t *testing.T) {
	idp := newKeyServer(t, nil)
	idp.answer(http.StatusServiceUnavailable, nil)
	log, logs := jsonLog()
	keys := NewKeys("")
	f := newKeyFetcher("the identity provider", idp.URL, time.Hour, keys, log)
	if f.retry != 10*time.Second {
		t.Errorf("retry after %v, want 10s", f.retry)
	}
	f.retry = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.Run(ctx)
	for deadline := time.Now().Add(5 * time.Second); idp.downloads.Load() < 3; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d downloads, want more after a failed one", idp.downloads.Load())
		}
	}
	idp.answer(http.StatusOK, querytest.KeySet(t, querytest.NewSigner(t, "idp-1")))
	select {
	case <-keys.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("the identity provider's keys never arrived")
	}
	if n := strings.Count(logs.String(), "failed"); n != 1 {
		t.Errorf("the failure was logged %d times, want once:\n%s", n, logs.String())
	}
}

// TestUserKeysStayInMemory: an identity provider's keys are downloaded without
// a keys file; until they arrive every token is refused as unchecked.
func TestUserKeysStayInMemory(t *testing.T) {
	idp := querytest.NewSigner(t, "idp-1")
	if _, err := fileLogin(NewKeys("")).verify(userToken(t, idp, "acme"), testNow); !errors.Is(err, errNoKeys) {
		t.Errorf("a token before any keys: %v, want errNoKeys", err)
	}
	srv := newKeyServer(t, querytest.KeySet(t, idp))
	t.Chdir(t.TempDir())
	log, logs := jsonLog()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	keys := StartUserKeys(ctx, srv.URL, "", log)
	select {
	case <-keys.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("the identity provider's keys never arrived")
	}
	if !verifies(t, keys, idp) || verifies(t, keys, querytest.NewSigner(t, "k1")) {
		t.Error("the keys in use aren't the identity provider's")
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 || logs.String() != "" {
		t.Errorf("files %v, %v and logs %q, want none", files, err, logs.String())
	}
}
