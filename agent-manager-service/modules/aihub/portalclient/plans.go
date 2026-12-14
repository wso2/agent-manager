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

package portalclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	// plansPageSize is below the portal's own maximum page size.
	plansPageSize = 50
	// plansMaxPages bounds the listing loop: running into it is an error, not a
	// short list, so a plan the portal has is never taken for a missing one.
	plansMaxPages = 250
	// plansMaxResponseBytes bounds one page of the plan listing.
	plansMaxResponseBytes = 1 << 20
)

// Plan is a subscription plan as the portal keeps it. Handle is its id there
// and also its reference: the portal names the plan by it in the subscription
// events it sends back, as for Platform API.
type Plan struct {
	Handle      string
	DisplayName string
	// Limits are the plan's request limits; none means unlimited.
	Limits []PlanLimit
	// Paid is set on a plan the portal lists with pricing.
	Paid bool
}

// PlanLimit allows LimitCount requests per TimeAmount TimeUnit.
type PlanLimit struct {
	LimitType  string `json:"limitType"`
	LimitCount int    `json:"limitCount"`
	TimeUnit   string `json:"timeUnit,omitempty"`
	TimeAmount int    `json:"timeAmount"`
}

// LimitTypeRequestCount is the portal's request limit.
const LimitTypeRequestCount = "REQUEST_COUNT"

type planList struct {
	List []struct {
		ID          string           `json:"id"`
		DisplayName string           `json:"displayName"`
		Limits      []PlanLimit      `json:"limits"`
		Pricing     *json.RawMessage `json:"pricing"`
	} `json:"list"`
	Pagination struct {
		Total int `json:"total"`
	} `json:"pagination"`
}

// planCreate is one entry of the portal's bulk plan create (free plans only).
type planCreate struct {
	ID          string      `json:"id"`
	RefID       string      `json:"refId"`
	DisplayName string      `json:"displayName"`
	Limits      []PlanLimit `json:"limits,omitempty"`
}

// planUpdate is one entry of the portal's bulk plan update. Limits are always
// sent: the portal keeps a plan's limits when the field is absent.
type planUpdate struct {
	ID          string      `json:"id"`
	DisplayName string      `json:"displayName"`
	Limits      []PlanLimit `json:"limits"`
}

func plansURL(t Target) string {
	return strings.TrimRight(t.BaseURL, "/") + restBase + "/subscription-plans"
}

func (c *client) FindPlans(ctx context.Context, t Target, handles []string) (map[string]Plan, error) {
	wanted := make(map[string]bool, len(handles))
	for _, h := range handles {
		wanted[h] = true
	}
	found := make(map[string]Plan, len(handles))
	if len(wanted) == 0 {
		return found, nil
	}
	for page := 0; page < plansMaxPages; page++ {
		offset := page * plansPageSize
		list, err := c.plansPage(ctx, t, offset)
		if err != nil {
			return nil, err
		}
		for _, item := range list.List {
			if wanted[item.ID] {
				found[item.ID] = Plan{
					Handle: item.ID, DisplayName: item.DisplayName, Limits: item.Limits,
					Paid: item.Pricing != nil && string(*item.Pricing) != "null",
				}
			}
		}
		if len(found) == len(wanted) || len(list.List) == 0 || offset+len(list.List) >= list.Pagination.Total {
			return found, nil
		}
	}
	return nil, &Error{Failure: FailureUnexpectedStatus, err: fmt.Errorf("the plan listing exceeds %d pages", plansMaxPages)}
}

func (c *client) plansPage(ctx context.Context, t Target, offset int) (*planList, error) {
	target := fmt.Sprintf("%s?limit=%d&offset=%d", plansURL(t), plansPageSize, offset)
	resp, err := c.do(ctx, t, http.MethodGet, target, nil, "", true)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer drain(resp)
		return nil, statusError(resp)
	}
	defer drain(resp)
	var list planList
	if err := json.NewDecoder(io.LimitReader(resp.Body, plansMaxResponseBytes)).Decode(&list); err != nil {
		return nil, &Error{
			Failure: FailureUnexpectedStatus, StatusCode: resp.StatusCode,
			err: fmt.Errorf("unreadable plan listing: %w", err),
		}
	}
	return &list, nil
}

// CreatePlans creates free plans in one bulk request, which the portal applies
// all or nothing. Not retried: a lost reply would make the retry a conflict.
func (c *client) CreatePlans(ctx context.Context, t Target, plans []Plan) error {
	if len(plans) == 0 {
		return nil
	}
	payload := make([]planCreate, 0, len(plans))
	for _, p := range plans {
		entry := planCreate{ID: p.Handle, RefID: p.Handle, DisplayName: p.DisplayName}
		if len(p.Limits) > 0 {
			entry.Limits = p.Limits
		}
		payload = append(payload, entry)
	}
	return c.sendPlans(ctx, t, http.MethodPost, payload, false, http.StatusCreated)
}

// UpdatePlans updates plans' names and limits in one bulk request, all or
// nothing. A plan the portal no longer has is created again (201).
func (c *client) UpdatePlans(ctx context.Context, t Target, plans []Plan) error {
	if len(plans) == 0 {
		return nil
	}
	payload := make([]planUpdate, 0, len(plans))
	for _, p := range plans {
		limits := p.Limits
		if limits == nil {
			limits = []PlanLimit{}
		}
		payload = append(payload, planUpdate{ID: p.Handle, DisplayName: p.DisplayName, Limits: limits})
	}
	return c.sendPlans(ctx, t, http.MethodPut, payload, true, http.StatusOK, http.StatusCreated)
}

func (c *client) sendPlans(ctx context.Context, t Target, method string, payload any, retry bool, ok ...int) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to encode subscription plans: %w", err)
	}
	resp, err := c.do(ctx, t, method, plansURL(t), body, "application/json", retry)
	if err != nil {
		return err
	}
	defer drain(resp)
	for _, status := range ok {
		if resp.StatusCode == status {
			return nil
		}
	}
	return statusError(resp)
}

// DeletePlan removes a plan; one the portal no longer has is not an error.
func (c *client) DeletePlan(ctx context.Context, t Target, handle string) error {
	if strings.TrimSpace(handle) == "" {
		return errors.New("a plan handle is required")
	}
	resp, err := c.do(ctx, t, http.MethodDelete, plansURL(t)+"/"+url.PathEscape(handle), nil, "", true)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return statusError(resp)
}
