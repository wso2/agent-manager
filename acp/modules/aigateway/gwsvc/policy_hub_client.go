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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const policyHubPageSize = 50

// HubPolicy is one policy entry from the public WSO2 policy hub.
type HubPolicy struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	DisplayName string   `json:"displayName"`
	Description string   `json:"description"`
	Categories  []string `json:"categories"`
	IsLatest    bool     `json:"isLatest"`
}

// PolicyHubClient reads the public policy hub catalog.
type PolicyHubClient interface {
	// Snapshot returns every hub policy (all categories). ok=false means no data at
	// all: hub disabled, or never fetched successfully. Stale data returns ok=true.
	Snapshot(ctx context.Context) (policies []HubPolicy, ok bool)
}

// policyHubFailureBackoff is how long after a failed refresh the client serves
// whatever it has without retrying.
const policyHubFailureBackoff = 30 * time.Second

type policyHubClient struct {
	baseURL string
	ttl     time.Duration
	timeout time.Duration
	backoff time.Duration
	hc      *http.Client

	mu        sync.Mutex
	policies  []HubPolicy
	fetchedAt time.Time
	failedAt  time.Time
	hasData   bool
	inflight  chan struct{} // non-nil while a refresh is running; closed when it ends
}

// NewPolicyHubClient builds a cached hub client. An empty baseURL disables the hub.
func NewPolicyHubClient(baseURL string, ttl, timeout time.Duration, hc *http.Client) PolicyHubClient {
	if hc == nil {
		hc = &http.Client{}
	}
	return &policyHubClient{
		baseURL: strings.TrimSpace(baseURL), ttl: ttl, timeout: timeout,
		backoff: policyHubFailureBackoff, hc: hc,
	}
}

// snapshotLocked returns a copy of the cache. Caller holds c.mu.
func (c *policyHubClient) snapshotLocked() ([]HubPolicy, bool) {
	if !c.hasData {
		return nil, false
	}
	return append([]HubPolicy(nil), c.policies...), true
}

func (c *policyHubClient) Snapshot(ctx context.Context) ([]HubPolicy, bool) {
	if c.baseURL == "" {
		return nil, false
	}
	c.mu.Lock()
	if c.hasData && time.Since(c.fetchedAt) < c.ttl {
		defer c.mu.Unlock()
		return c.snapshotLocked()
	}
	if !c.failedAt.IsZero() && time.Since(c.failedAt) < c.backoff {
		defer c.mu.Unlock()
		return c.snapshotLocked()
	}
	if c.inflight == nil {
		// The refresh is shared with every caller that arrives while it runs, so it runs on its own, detached from
		// this caller's context: a cancelled caller neither aborts it nor counts as a hub failure.
		c.inflight = make(chan struct{})
		go c.refresh(context.WithoutCancel(ctx), c.inflight)
	} else if c.hasData {
		// A refresh is already running: serve stale data meanwhile.
		defer c.mu.Unlock()
		return c.snapshotLocked()
	}
	wait := c.inflight
	c.mu.Unlock()
	select {
	case <-wait:
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

// refresh fetches the whole catalog into the cache, then closes done. A failure, or a panic, keeps the last complete
// catalog and starts the backoff.
func (c *policyHubClient) refresh(ctx context.Context, done chan struct{}) {
	var fresh []HubPolicy
	err := errors.New("policy hub refresh panicked")
	defer func() {
		recovered := recover()
		c.mu.Lock()
		if err != nil {
			c.failedAt = time.Now()
		} else {
			c.policies, c.fetchedAt, c.hasData, c.failedAt = fresh, time.Now(), true, time.Time{}
		}
		c.inflight = nil
		c.mu.Unlock()
		close(done)

		// Logged where the backoff starts, so a down hub warns once per window rather than per request, and after
		// the lock is released and waiters are notified, so a slow log write blocks neither.
		switch {
		case recovered != nil:
			slog.Error("policy hub refresh panicked; serving cached data if any and retrying after backoff",
				"panic", fmt.Sprint(recovered), "host", c.hostForLog(), "backoff", c.backoff)
		case err != nil:
			slog.Warn("policy hub fetch failed; serving cached data if any and retrying after backoff",
				"error", sanitizeHubError(err), "host", c.hostForLog(), "backoff", c.backoff)
		}
	}()
	fetchCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	fresh, err = c.fetchAll(fetchCtx)
}

// hostForLog returns only the hub URL's host: the path or query could carry credentials.
func (c *policyHubClient) hostForLog() string {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return ""
	}
	return u.Host
}

// sanitizeHubError drops the request URL that net/http embeds in transport errors.
func sanitizeHubError(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}

type hubPageResponse struct {
	Data       []HubPolicy `json:"data"`
	Pagination struct {
		// Total is a pointer so that a page without it is told apart from an empty catalog.
		Total *int `json:"total"`
	} `json:"pagination"`
}

func (c *policyHubClient) fetchAll(ctx context.Context) ([]HubPolicy, error) {
	all := []HubPolicy{}
	for offset := 0; ; {
		page, err := c.fetchPage(ctx, offset)
		if err != nil {
			return nil, err
		}
		// A page without a total, or one that does not add up, cannot say whether the listing is complete: failing
		// keeps the last complete catalog.
		if page.Pagination.Total == nil || *page.Pagination.Total < 0 {
			return nil, fmt.Errorf("policy hub page at offset %d has no valid pagination total", offset)
		}
		total := *page.Pagination.Total
		all = append(all, page.Data...)
		offset += len(page.Data)
		if offset > total {
			return nil, fmt.Errorf("policy hub returned %d policies, more than its total of %d", offset, total)
		}
		if offset == total {
			return all, nil
		}
		// An empty page before the advertised total is a truncated listing (and would loop forever).
		if len(page.Data) == 0 {
			return nil, fmt.Errorf("policy hub returned an empty page at offset %d of %d", offset, total)
		}
	}
}

func (c *policyHubClient) fetchPage(ctx context.Context, offset int) (*hubPageResponse, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid policy hub URL: %w", err)
	}
	q := u.Query()
	q.Set("offset", strconv.Itoa(offset))
	q.Set("limit", strconv.Itoa(policyHubPageSize))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("policy hub returned status %d", resp.StatusCode)
	}
	var page hubPageResponse
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return nil, fmt.Errorf("decode policy hub response: %w", err)
	}
	return &page, nil
}
