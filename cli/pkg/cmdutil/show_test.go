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

package cmdutil

import (
	"testing"
	"time"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

func TestAuthSummaryNeverShowsTheValue(t *testing.T) {
	header, secret := "Authorization", "sk-SECRET"
	cases := []struct {
		auth *amsvc.UpstreamAuth
		want string
	}{
		{nil, "none"},
		{&amsvc.UpstreamAuth{}, "none"},
		{&amsvc.UpstreamAuth{Type: "api-key", Value: &secret}, "api-key"},
		{&amsvc.UpstreamAuth{Type: "api-key", Header: &header, Value: &secret}, "api-key in Authorization"},
	}
	for _, c := range cases {
		if got := AuthSummary(c.auth); got != c.want {
			t.Errorf("AuthSummary(%+v) = %q, want %q", c.auth, got, c.want)
		}
	}
}

func TestYesNo(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		b    *bool
		def  bool
		want string
	}{{nil, true, "yes"}, {nil, false, "no"}, {&yes, false, "yes"}, {&no, true, "no"}} {
		if got := YesNo(c.b, c.def); got != c.want {
			t.Errorf("YesNo(%v, %v) = %q, want %q", c.b, c.def, got, c.want)
		}
	}
}

func TestDateOf(t *testing.T) {
	ts := time.Date(2026, 12, 15, 3, 12, 48, 0, time.UTC)
	if got := DateOf(&ts); got != "2026-12-15" {
		t.Errorf("DateOf = %q", got)
	}
	if got := DateOf(nil); got != "-" {
		t.Errorf("DateOf(nil) = %q, want -", got)
	}
}

func TestDeref(t *testing.T) {
	empty, v := "", "x"
	for _, c := range []struct {
		s    *string
		want string
	}{{nil, "-"}, {&empty, "-"}, {&v, "x"}} {
		if got := Deref(c.s); got != c.want {
			t.Errorf("Deref(%v) = %q, want %q", c.s, got, c.want)
		}
	}
}
