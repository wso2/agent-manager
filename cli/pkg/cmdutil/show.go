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
	"fmt"
	"time"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// AuthSummary describes upstream auth without its value, which is a secret:
// "api-key in Authorization", or "none".
func AuthSummary(a *amsvc.UpstreamAuth) string {
	if a == nil || a.Type == "" {
		return "none"
	}
	if a.Header != nil && *a.Header != "" {
		return fmt.Sprintf("%s in %s", a.Type, *a.Header)
	}
	return string(a.Type)
}

// YesNo prints an optional flag, using def when the server left it out.
func YesNo(b *bool, def bool) string {
	v := def
	if b != nil {
		v = *b
	}
	if v {
		return "yes"
	}
	return "no"
}

// DateOf prints a timestamp's date, or "-" when it is absent.
func DateOf(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.Format("2006-01-02")
}

// Deref returns *s, or "-" for nil or empty, for detail lines.
func Deref(s *string) string {
	if s == nil || *s == "" {
		return "-"
	}
	return *s
}
