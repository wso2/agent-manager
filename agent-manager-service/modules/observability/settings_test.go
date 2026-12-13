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

package observability

import (
	"slices"
	"testing"
)

// TestEverySettingIsDocumented: the manifest's Settings are exactly the keys
// the module reads, so the configuration reference stays complete. The
// module reads only its control settings; the data plane's are its own.
func TestEverySettingIsDocumented(t *testing.T) {
	var read []string
	_, err := agentSetup(func(key string) string {
		read = append(read, key)
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	var documented []string
	for _, s := range (module{}).Manifest().Settings {
		documented = append(documented, s.Key)
		if s.Description == "" {
			t.Errorf("%s has no description", s.Key)
		}
	}
	slices.Sort(read)
	slices.Sort(documented)
	if !slices.Equal(read, documented) {
		t.Errorf("read %v, documented %v", read, documented)
	}
}
