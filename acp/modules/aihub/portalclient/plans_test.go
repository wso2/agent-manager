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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestFindPlansPagesUntilAllAreFound(t *testing.T) {
	var offsets []string
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api-portal/api/v0.9/subscription-plans", r.URL.Path)
		assert.Equal(t, testAuth, r.Header.Get("Authorization"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		offsets = append(offsets, r.URL.Query().Get("offset"))
		// 120 plans in all: p0 … p119; p60 is paid.
		var items []map[string]any
		for i := offset; i < min(offset+plansPageSize, 120); i++ {
			item := map[string]any{"id": fmt.Sprintf("p%d", i), "displayName": fmt.Sprintf("P%d", i)}
			if i == 60 {
				item["pricing"] = map[string]any{"pricingType": "FLAT"}
				item["limits"] = []map[string]any{{"limitType": "REQUEST_COUNT", "limitCount": 10, "timeUnit": "MINUTE", "timeAmount": 1}}
			}
			items = append(items, item)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"list": items, "pagination": map[string]any{"total": 120}})
	})
	got, err := c.FindPlans(context.Background(), target(srv), []string{"p3", "p60", "missing"})
	require.NoError(t, err)
	assert.Equal(t, []string{"0", "50", "100"}, offsets, "reads to the end while a plan is still missing")
	assert.Equal(t, map[string]Plan{
		"p3": {Handle: "p3", DisplayName: "P3"},
		"p60": {
			Handle: "p60", DisplayName: "P60", Paid: true,
			Limits: []PlanLimit{{LimitType: "REQUEST_COUNT", LimitCount: 10, TimeUnit: "MINUTE", TimeAmount: 1}},
		},
	}, got)
}

func TestFindPlansStopsOnceAllAreFound(t *testing.T) {
	calls := 0
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"list": []map[string]any{{"id": "gold", "displayName": "Gold"}}, "pagination": map[string]any{"total": 500},
		})
	})
	got, err := c.FindPlans(context.Background(), target(srv), []string{"gold"})
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, 1, calls)
}

func TestFindPlansRefusedKey(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	_, err := c.FindPlans(context.Background(), target(srv), []string{"gold"})
	var pe *Error
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, FailureUnauthorized, pe.Failure)
}

func TestCreatePlansSendsTheHandleAsIDAndReference(t *testing.T) {
	srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		body, _ := io.ReadAll(r.Body)
		assert.JSONEq(t, `[
			{"id":"gold","refId":"gold","displayName":"Gold","limits":[{"limitType":"REQUEST_COUNT","limitCount":100,"timeUnit":"MINUTE","timeAmount":1}]},
			{"id":"free","refId":"free","displayName":"Free"}
		]`, string(body), "an unlimited plan is sent with no limits")
		w.WriteHeader(http.StatusCreated)
	})
	err := c.CreatePlans(context.Background(), target(srv), []Plan{
		{Handle: "gold", DisplayName: "Gold", Limits: []PlanLimit{{LimitType: "REQUEST_COUNT", LimitCount: 100, TimeUnit: "MINUTE", TimeAmount: 1}}},
		{Handle: "free", DisplayName: "Free", Limits: []PlanLimit{}},
	})
	require.NoError(t, err)
}

func TestCreatePlansIsNotRetried(t *testing.T) {
	calls := 0
	srv, c := newPortal(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadGateway)
	})
	err := c.CreatePlans(context.Background(), target(srv), []Plan{{Handle: "gold", DisplayName: "Gold"}})
	require.Error(t, err)
	assert.Equal(t, 1, calls)
}

func TestUpdatePlansAlwaysSendsLimits(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusCreated} {
		srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodPut, r.Method)
			body, _ := io.ReadAll(r.Body)
			assert.JSONEq(t, `[{"id":"free","displayName":"Free","limits":[]}]`, string(body),
				"limits [] clears them; absent would keep the portal's")
			w.WriteHeader(status)
		})
		require.NoError(t, c.UpdatePlans(context.Background(), target(srv), []Plan{{Handle: "free", DisplayName: "Free"}}))
	}
}

func TestNoPlansSendsNothing(t *testing.T) {
	srv, c := newPortal(t, func(http.ResponseWriter, *http.Request) { t.Fatal("no request expected") })
	require.NoError(t, c.CreatePlans(context.Background(), target(srv), nil))
	require.NoError(t, c.UpdatePlans(context.Background(), target(srv), nil))
	got, err := c.FindPlans(context.Background(), target(srv), nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestDeletePlan(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNoContent, http.StatusNotFound} {
		srv, c := newPortal(t, func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodDelete, r.Method)
			assert.Equal(t, "/api-portal/api/v0.9/subscription-plans/gold", r.URL.Path)
			w.WriteHeader(status)
		})
		require.NoError(t, c.DeletePlan(context.Background(), target(srv), "gold"))
	}
}

func TestListingMetadataNamesItsPlans(t *testing.T) {
	for _, tc := range []struct {
		plans []string
		want  []any
	}{
		{plans: []string{"gold", "free"}, want: []any{"gold", "free"}},
		{plans: nil, want: []any{}},
	} {
		body, contentType, err := buildMultipart(MCPServer, Listing{Handle: "h", DisplayName: "H", Version: "v1", SubscriptionPlans: tc.plans})
		require.NoError(t, err)
		meta := metadataPart(t, body, contentType)
		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(meta, &doc))
		assert.Equal(t, tc.want, doc["spec"].(map[string]any)["subscriptionPlans"])
	}
}

// metadataPart reads the metadata part of a listing push.
func metadataPart(t *testing.T, body []byte, contentType string) []byte {
	t.Helper()
	_, params, err := mime.ParseMediaType(contentType)
	require.NoError(t, err)
	r := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		part, err := r.NextPart()
		require.NoError(t, err, "no metadata part")
		if part.FormName() == "metadata" {
			raw, err := io.ReadAll(part)
			require.NoError(t, err)
			return raw
		}
	}
}
