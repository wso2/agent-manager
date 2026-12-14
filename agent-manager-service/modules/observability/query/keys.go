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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

const (
	// keysInterval is how often public keys are downloaded.
	keysInterval = 5 * time.Minute
	// keysRetry is how soon a failed download is tried again.
	keysRetry = 10 * time.Second
	// keysTimeout bounds one download.
	keysTimeout = 10 * time.Second
	// maxKeySetBytes caps a downloaded key set.
	maxKeySetBytes = 1 << 20
)

// fetchState is where the key downloads stand; the fetcher logs each change.
type fetchState int

const (
	fetchGood fetchState = iota
	fetchFailed
	fetchInvalid
)

// moduleState is whether the core has the module on, from the heartbeats.
type moduleState interface {
	Off() bool
	Changed() <-chan struct{}
}

// KeyFetcher keeps keys current with the public keys at a URL, in memory,
// and in a saved copy when it has one.
type KeyFetcher struct {
	// whose names the keys in the log.
	whose string
	// url is the keys' address. Empty, the address is found: the one
	// issuer's discovery document names, looked up again (lookUp) after a
	// download from it fails.
	url    string
	issuer string
	found  string
	lookUp bool
	every  time.Duration
	retry  time.Duration
	client *http.Client
	keys   *Keys
	log    *slog.Logger
	now    func() time.Time
	state  fetchState
	// saved is the file that keeps the last good keys; empty, none does.
	saved string
	// saveFailed is whether the last save failed, so a failure logs once.
	saveFailed bool
}

// newKeyFetcher downloads the JWK Set at keysURL into keys. It checks an
// https server's certificate and follows no redirect.
func newKeyFetcher(whose, keysURL string, every time.Duration, keys *Keys, log *slog.Logger) *KeyFetcher {
	client := &http.Client{
		Timeout:       keysTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &KeyFetcher{
		whose: whose, url: keysURL, every: every, retry: keysRetry,
		client: client, keys: keys, log: log, now: time.Now,
	}
}

// CheckKeysURL refuses a URL keys can't be downloaded from.
func CheckKeysURL(keysURL string) error {
	u, err := url.Parse(keysURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("must be an http or https URL with no login")
	}
	return nil
}

// StartKeys downloads the public keys that check user tokens until ctx ends:
// whose names them in the log. They come from keysURL, or, when it is empty,
// from the address issuer's discovery document names. With a saved file, it
// starts with the keys saved there from keysURL, so tokens are checked while
// keysURL is down, and saves each good download there; without one, or until
// the first good download, every token is refused as unchecked.
func StartKeys(ctx context.Context, whose, keysURL, issuer, saved string, log *slog.Logger) *Keys {
	keys := NewKeys()
	if saved != "" {
		switch at, err := loadSavedKeys(saved, keysURL, keys); {
		case err == nil:
			log.Info("observability-query: loaded "+whose+"'s saved public keys", "fetchedAt", at)
		case !errors.Is(err, fs.ErrNotExist):
			log.Warn("observability-query: "+whose+"'s saved public keys can't be used; waiting for a download", "error", err)
		}
	}
	f := newKeyFetcher(whose, keysURL, keysInterval, keys, log)
	f.issuer, f.saved = issuer, saved
	go f.Run(ctx)
	return keys
}

// savedKeys is the file that keeps the last good keys: the set as
// downloaded, where from and when.
type savedKeys struct {
	URL       string          `json:"url"`
	FetchedAt time.Time       `json:"fetchedAt"`
	Keys      json.RawMessage `json:"keys"`
}

// loadSavedKeys puts the keys saved at path into keys, when they came from
// keysURL, and returns when they were downloaded.
func loadSavedKeys(path, keysURL string, keys *Keys) (time.Time, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, err
	}
	var s savedKeys
	if err := json.Unmarshal(b, &s); err != nil {
		return time.Time{}, errors.New("not a saved key set")
	}
	if keysURL == "" || s.URL != keysURL {
		return time.Time{}, errors.New("they came from another address")
	}
	set, err := parseKeySet(s.Keys)
	if err != nil {
		return time.Time{}, err
	}
	keys.set(set, s.FetchedAt)
	return s.FetchedAt, nil
}

// save writes raw, a good set downloaded at, to the saved file: to a new
// file first, then renamed over the last, so a crash leaves one or the other.
func (f *KeyFetcher) save(raw []byte, at time.Time) {
	err := writeSaved(f.saved, savedKeys{URL: f.url, FetchedAt: at.UTC(), Keys: raw})
	switch {
	case err != nil && !f.saveFailed:
		f.log.Warn("observability-query: saving "+f.whose+"'s public keys failed; they are used from memory", "error", err)
	case err == nil && f.saveFailed:
		f.log.Info("observability-query: saving " + f.whose + "'s public keys again")
	}
	f.saveFailed = err != nil
}

// writeSaved writes s to path, mode 0600.
func writeSaved(path string, s savedKeys) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writePrivate(path, b)
}

// writePrivate writes b to path, mode 0600, through a new file renamed over
// it, so a crash leaves the old or the new.
func writePrivate(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Run downloads the keys again and again until ctx ends.
func (f *KeyFetcher) Run(ctx context.Context) {
	for {
		f.Fetch(ctx)
		wait := f.every
		if f.state != fetchGood {
			wait = f.retry
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Fetch downloads the keys once and, when they are a good set, keeps them.
// Any failure keeps the last good keys.
func (f *KeyFetcher) Fetch(ctx context.Context) {
	raw, err := f.download(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		f.enter(fetchFailed, err)
		return
	}
	keys, err := parseKeySet(raw)
	if err != nil {
		f.lookUp = true
		f.enter(fetchInvalid, err)
		return
	}
	at := f.now()
	if f.saved != "" {
		f.save(raw, at)
	}
	f.keys.set(keys, at)
	f.enter(fetchGood, nil)
}

// download is the body at the fetcher's URL, or, when it has none, at the
// one the issuer's discovery document names. That one is kept while downloads
// from it work, and looked up again after one fails or isn't a key set.
func (f *KeyFetcher) download(ctx context.Context) ([]byte, error) {
	keysURL := f.url
	if keysURL == "" {
		if f.found == "" || f.lookUp {
			u, err := discoverKeysURL(ctx, f.client, f.issuer)
			if err != nil {
				return nil, fmt.Errorf("the discovery document of %s: %w", f.issuer, err)
			}
			if u != f.found {
				f.log.Info("observability-query: found "+f.whose+"'s public keys address in its discovery document", "url", u)
			}
			f.found, f.lookUp = u, false
		}
		keysURL = f.found
	}
	b, err := f.get(ctx, keysURL)
	f.lookUp = err != nil
	return b, err
}

// get is the body at keysURL, at most 1 MiB.
func (f *KeyFetcher) get(ctx context.Context, keysURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, keysURL, nil)
	if err != nil {
		return nil, errors.New("invalid keys URL")
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, redact(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("answered %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxKeySetBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading the answer: %w", err)
	}
	if len(b) > maxKeySetBytes {
		return nil, errors.New("the answer is over 1 MiB")
	}
	return b, nil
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
		f.log.Info("observability-query: downloading " + f.whose + "'s public keys again")
	case fetchFailed:
		f.log.Warn("observability-query: downloading "+f.whose+"'s public keys failed"+kept, "error", err)
	case fetchInvalid:
		f.log.Warn("observability-query: "+f.whose+"'s public keys hold no good key set"+kept, "error", err)
	}
}
