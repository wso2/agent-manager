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

package obsproto

import "testing"

func TestUserSubject(t *testing.T) {
	if s := UserSubject("u1"); s != "user:u1" || !IsUserSubject(s) {
		t.Errorf("UserSubject(u1) = %q, IsUserSubject = %v", s, IsUserSubject(s))
	}
	for _, s := range []string{"", "user:", "observability-query", "users:u1", "workload:q"} {
		if IsUserSubject(s) {
			t.Errorf("IsUserSubject(%q) = true", s)
		}
	}
}
