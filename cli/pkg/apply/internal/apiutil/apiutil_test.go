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

package apiutil

import (
	"net/http"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

func TestServerErrMapping(t *testing.T) {
	reason := "why"
	body := &amsvc.ErrorResponse{Code: "BOOM", Message: "no", Reason: &reason}
	cases := []struct {
		name   string
		resp   *http.Response
		body   *amsvc.ErrorResponse
		code   string
		status int
	}{
		{"501 is feature unavailable", &http.Response{StatusCode: 501}, nil, clierr.FeatureUnavailable, 501},
		{"401 without body", &http.Response{StatusCode: 401}, nil, clierr.Unauthorized, 401},
		{"500 without body", &http.Response{StatusCode: 500}, nil, clierr.ServerInvalid, 500},
		{"nil response", nil, nil, clierr.ServerInvalid, 0},
		{"server body wins", &http.Response{StatusCode: 409}, body, "BOOM", 409},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ServerErr(tc.resp, tc.body)
			if got.Code != tc.code || got.Status != tc.status {
				t.Errorf("got %s/%d, want %s/%d", got.Code, got.Status, tc.code, tc.status)
			}
		})
	}
}

func TestFirstErrAndStatusHelpers(t *testing.T) {
	a, b := &amsvc.ErrorResponse{Code: "A"}, &amsvc.ErrorResponse{Code: "B"}
	if FirstErr(nil, b, a) != b || FirstErr(nil, nil) != nil {
		t.Error("FirstErr must return the first non-nil body")
	}
	if !Is2xx(&http.Response{StatusCode: 204}) || Is2xx(&http.Response{StatusCode: 404}) || Is2xx(nil) {
		t.Error("Is2xx")
	}
	if !IsNotFound(&http.Response{StatusCode: 404}) || IsNotFound(nil) {
		t.Error("IsNotFound")
	}
	if !IsNotImplemented(&http.Response{StatusCode: 501}) || IsNotImplemented(&http.Response{StatusCode: 500}) || IsNotImplemented(nil) {
		t.Error("IsNotImplemented")
	}
}

func TestToMapAndDecodeInto(t *testing.T) {
	type req struct {
		Name string `json:"name"`
	}
	m, err := ToMap(req{Name: "x"})
	if err != nil || m["name"] != "x" {
		t.Fatalf("ToMap = %v, %v", m, err)
	}
	var out req
	if err := DecodeInto(m, &out); err != nil || out.Name != "x" {
		t.Fatalf("DecodeInto = %+v, %v", out, err)
	}
	if err := DecodeInto(map[string]any{"name": 3}, &out); err == nil {
		t.Error("a mistyped field must fail with a validation error")
	}
	if _, err := ToMap(make(chan int)); err == nil {
		t.Error("ToMap of an unencodable value must fail")
	}
}

func TestNextPage(t *testing.T) {
	cases := []struct {
		offset, got, total int
		next               int
		more               bool
	}{
		{0, 100, 250, 100, true},
		{0, 99, 101, 99, true}, // shortened page, more remain
		{100, 50, 150, 150, false},
		{0, 100, 100, 100, true}, // full page: one more read to be sure
		{100, 0, 100, 100, false},
		{0, 3, 0, 3, false}, // no total, short page
	}
	for _, c := range cases {
		next, more := NextPage(c.offset, c.got, c.total, 100)
		if next != c.next || more != c.more {
			t.Errorf("NextPage(%d, %d, %d) = %d, %v; want %d, %v", c.offset, c.got, c.total, next, more, c.next, c.more)
		}
	}
}
