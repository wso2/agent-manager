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
	"math"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func TestPageValidate(t *testing.T) {
	for _, p := range []Page{{Limit: 1}, {Limit: MaxPageLimit, Offset: 500}, {Limit: 1, Offset: math.MaxInt32}} {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	for _, tc := range []struct {
		p    Page
		want string
	}{{Page{Limit: 0}, "--limit must be between 1 and 100"}, {Page{Limit: 101}, "--limit"}, {Page{Limit: 5, Offset: -1}, "--offset must not be negative"},
		{Page{Limit: 5, Offset: math.MaxInt32 + 1}, "--offset must be at most 2147483647"}} {
		if err := tc.p.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: err = %v", tc.p, err)
		}
	}
	limit, offset := Page{Limit: 7, Offset: 3}.Query()
	if *limit != 7 || *offset != 3 {
		t.Errorf("query = %d, %d", *limit, *offset)
	}
}

func TestAddPageFlags(t *testing.T) {
	var p Page
	cmd := &cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }}
	AddPageFlags(cmd, &p)
	if p.Limit != DefaultPageLimit || p.Offset != 0 {
		t.Errorf("defaults = %+v", p)
	}
	cmd.SetArgs([]string{"--limit", "10", "--offset", "20"})
	if err := cmd.Execute(); err != nil || p.Limit != 10 || p.Offset != 20 {
		t.Errorf("parsed = %+v, %v", p, err)
	}
}

func TestPrintMore(t *testing.T) {
	total := int32(120)
	cases := []struct {
		p     Page
		shown int
		pg    *amsvc.Pagination
		want  string
	}{
		{Page{Limit: 50}, 50, &amsvc.Pagination{Total: &total}, "Showing 1-50 of 120; use --offset 50 for more.\n"},
		{Page{Limit: 50, Offset: 100}, 20, &amsvc.Pagination{Total: &total}, ""},
		{Page{Limit: 50}, 50, &amsvc.Pagination{}, ""},
		{Page{Limit: 50}, 50, nil, ""},
		{Page{Limit: 50, Offset: 500}, 0, &amsvc.Pagination{Total: &total}, ""},
	}
	for _, tc := range cases {
		ios, _, _, errOut := iostreams.Test()
		PrintMore(ios, tc.p, tc.shown, tc.pg)
		if errOut.String() != tc.want {
			t.Errorf("%+v: stderr = %q, want %q", tc.p, errOut.String(), tc.want)
		}
	}
}
