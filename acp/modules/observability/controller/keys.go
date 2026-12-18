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
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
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

// moduleState is whether the core has the module on, from how it answers the channel.
type moduleState interface {
	Off() bool
	Changed() <-chan struct{}
}

// KeyFetcher keeps keys current with the public keys at a URL, in memory only.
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

// StartKeys downloads the public keys that check user tokens until ctx ends,
// and keeps them in memory only: whose names them in the log. They come from
// keysURL, or, when it is empty, from the address issuer's discovery document
// names. Until the first good download every token is refused as unchecked.
func StartKeys(ctx context.Context, whose, keysURL, issuer string, log *slog.Logger) *Keys {
	keys := NewKeys()
	f := newKeyFetcher(whose, keysURL, keysInterval, keys, log)
	f.issuer = issuer
	go f.Run(ctx)
	return keys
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
	f.keys.set(keys, f.now())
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
				f.log.Info("observability-controller: found "+f.whose+"'s public keys address in its discovery document", "url", u)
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
		f.log.Info("observability-controller: downloading " + f.whose + "'s public keys again")
	case fetchFailed:
		f.log.Warn("observability-controller: downloading "+f.whose+"'s public keys failed"+kept, "error", err)
	case fetchInvalid:
		f.log.Warn("observability-controller: "+f.whose+"'s public keys hold no good key set"+kept, "error", err)
	}
}
