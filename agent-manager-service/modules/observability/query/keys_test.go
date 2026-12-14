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
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// verifies reports whether keys accept a user token signed by s.
func verifies(t *testing.T, keys *Keys, s querytest.Signer) bool {
	t.Helper()
	_, err := fileLogin(keys).verify(userToken(t, s, "acme"), testNow)
	return err == nil
}

// TestKeyFetchReplacesTheKeys: a new key set replaces the keys in use, and
// the same keys again count as a good fetch.
func TestKeyFetchReplacesTheKeys(t *testing.T) {
	old, rotated := querytest.NewSigner(t, "k1"), querytest.NewSigner(t, "k2")
	core := newKeyServer(t, querytest.KeySet(t, rotated))
	log, _ := jsonLog()
	keys := loadKeys(t, old)
	ctx := context.Background()
	kf := newKeyFetcher("amp-api", core.URL, keysInterval, keys, log)

	kf.Fetch(ctx)
	if !verifies(t, keys, rotated) || verifies(t, keys, old) {
		t.Error("the downloaded keys aren't the ones in use")
	}
	fetched := time.Now().Add(time.Hour)
	kf.now = func() time.Time { return fetched }
	kf.Fetch(ctx)
	if !keys.checkedAt().Equal(fetched) {
		t.Errorf("checked at %v, want the unchanged download's time %v", keys.checkedAt(), fetched)
	}
}

// TestKeyFetchKeepsTheLastGoodKeys: each kind of failure keeps the keys in
// use, and is logged once however often it repeats; the next good download is
// logged once too.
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
	} {
		t.Run(name, func(t *testing.T) {
			core := newKeyServer(t, tc.body)
			if tc.status != 0 {
				core.answer(tc.status, tc.body)
			}
			log, logs := jsonLog()
			keys := loadKeys(t, old)
			checked := keys.checkedAt()
			kf := newKeyFetcher("amp-api", core.URL, keysInterval, keys, log)
			if tc.breakIt != nil {
				tc.breakIt(kf)
			}
			ctx := context.Background()
			for range 3 {
				kf.Fetch(ctx)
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
			kf.url = core.URL
			for range 2 {
				kf.Fetch(ctx)
			}
			if !verifies(t, keys, rotated) {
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
	keys := NewKeys()
	newKeyFetcher("amp-api", srv.URL, keysInterval, keys, log).Fetch(context.Background())
	if _, ok := keys.key("k1"); ok || !strings.Contains(logs.String(), "certificate") {
		t.Errorf("keys from an untrusted server were kept, or the certificate wasn't blamed:\n%s", logs.String())
	}
}

// ready waits up to 5 seconds for keys to hold a set.
func ready(t *testing.T, keys *Keys) {
	t.Helper()
	select {
	case <-keys.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("the keys never arrived")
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
	keys := StartKeys(ctx, "amp-api", core.URL, "", "", log)
	ready(t, keys)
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

// TestStartKeysRefusesTokensUntilTheFirstGoodKeys: StartKeys returns at
// once, with amp-api down too; every token is refused as unchecked until the
// keys arrive.
func TestStartKeysRefusesTokensUntilTheFirstGoodKeys(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	core := newKeyServer(t, nil)
	core.answer(http.StatusServiceUnavailable, nil)
	log, _ := jsonLog()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	keys := StartKeys(ctx, "amp-api", core.URL, "", "", log)
	if _, err := fileLogin(keys).verify(userToken(t, signer, "acme"), testNow); !errors.Is(err, errNoKeys) {
		t.Errorf("a token before any keys: %v, want errNoKeys", err)
	}
	core.answer(http.StatusOK, querytest.KeySet(t, signer))
	keys2 := StartKeys(ctx, "amp-api", core.URL, "", "", log)
	ready(t, keys2)
	if !verifies(t, keys2, signer) {
		t.Error("the downloaded keys aren't in use")
	}
}

// TestAFailedDownloadIsTriedAgainSooner: an identity provider that isn't up yet
// doesn't cost a whole interval.
func TestAFailedDownloadIsTriedAgainSooner(t *testing.T) {
	idp := newKeyServer(t, nil)
	idp.answer(http.StatusServiceUnavailable, nil)
	log, logs := jsonLog()
	keys := NewKeys()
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
	ready(t, keys)
	if n := strings.Count(logs.String(), "failed"); n != 1 {
		t.Errorf("the failure was logged %d times, want once:\n%s", n, logs.String())
	}
}

// TestKeysStayInMemory: downloaded keys are kept without any file.
func TestKeysStayInMemory(t *testing.T) {
	idp := querytest.NewSigner(t, "idp-1")
	srv := newKeyServer(t, querytest.KeySet(t, idp))
	t.Chdir(t.TempDir())
	log, logs := jsonLog()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	keys := StartKeys(ctx, "the identity provider", srv.URL, "", "", log)
	ready(t, keys)
	if !verifies(t, keys, idp) || verifies(t, keys, querytest.NewSigner(t, "k1")) {
		t.Error("the keys in use aren't the identity provider's")
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 || logs.String() != "" {
		t.Errorf("files %v, %v and logs %q, want none", files, err, logs.String())
	}
}

// TestSavedKeysCheckTokensAfterARestartWhileTheCoreIsDown: a good download is
// saved, mode 0600; a restart while amp-api is down checks tokens at once with
// the saved keys, whose age counts from their download, and the next good
// download replaces them.
func TestSavedKeysCheckTokensAfterARestartWhileTheCoreIsDown(t *testing.T) {
	first, rotated := querytest.NewSigner(t, "k1"), querytest.NewSigner(t, "k2")
	core := newKeyServer(t, querytest.KeySet(t, first))
	saved := filepath.Join(t.TempDir(), "amp-api-keys.json")
	log, logs := jsonLog()
	ctx, cancel := context.WithCancel(context.Background())
	keys := StartKeys(ctx, "amp-api", core.URL, "", saved, log)
	ready(t, keys)
	fetched := keys.checkedAt()
	cancel()
	info, err := os.Stat(saved)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the saved keys: %v, %v, want a file with mode 0600", info, err)
	}

	core.answer(http.StatusServiceUnavailable, nil)
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	keys = StartKeys(ctx, "amp-api", core.URL, "", saved, log)
	select {
	case <-keys.Ready():
	default:
		t.Fatal("the saved keys weren't loaded at start")
	}
	if !verifies(t, keys, first) {
		t.Error("the saved keys don't check a token")
	}
	if !keys.checkedAt().Equal(fetched.UTC()) {
		t.Errorf("checked at %v, want the saved download's time %v", keys.checkedAt(), fetched)
	}
	if !strings.Contains(logs.String(), "loaded amp-api's saved public keys") {
		t.Errorf("the load wasn't logged:\n%s", logs.String())
	}

	core.answer(http.StatusOK, querytest.KeySet(t, rotated))
	f := newKeyFetcher("amp-api", core.URL, keysInterval, keys, log)
	f.saved = saved
	f.Fetch(ctx)
	restarted := NewKeys()
	if _, err := loadSavedKeys(saved, core.URL, restarted); err != nil || !verifies(t, restarted, rotated) || verifies(t, restarted, first) {
		t.Errorf("the saved keys aren't the last download's: %v", err)
	}
}

// TestSavedKeysOnlyFromTheirAddress: saved keys from another address, or a
// file that holds no key set, aren't loaded, and tokens wait for a download.
func TestSavedKeysOnlyFromTheirAddress(t *testing.T) {
	signer := querytest.NewSigner(t, "k1")
	dir := t.TempDir()
	other := filepath.Join(dir, "other.json")
	if err := writeSaved(other, savedKeys{URL: "http://elsewhere/jwks.json", FetchedAt: testNow, Keys: querytest.KeySet(t, signer)}); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	core := newKeyServer(t, nil)
	core.answer(http.StatusServiceUnavailable, nil)
	for name, path := range map[string]string{"another address": other, "no key set": broken, "no file": filepath.Join(dir, "missing.json")} {
		log, logs := jsonLog()
		ctx, cancel := context.WithCancel(context.Background())
		keys := StartKeys(ctx, "amp-api", core.URL, "", path, log)
		if _, err := fileLogin(keys).verify(userToken(t, signer, "acme"), testNow); !errors.Is(err, errNoKeys) {
			t.Errorf("%s: a token: %v, want errNoKeys", name, err)
		}
		if warned := strings.Contains(logs.String(), "saved public keys can't be used"); warned != (path != filepath.Join(dir, "missing.json")) {
			t.Errorf("%s: warned %v:\n%s", name, warned, logs.String())
		}
		cancel()
	}
}
