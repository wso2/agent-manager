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

package llmprovider

import (
	"strings"
	"testing"
)

// The spec pins version to ^v\d+\.\d+$. The old default "v1" cannot satisfy it and
// was accepted only because the server did not validate the pattern.
func TestDefaultVersionMatchesTheSpecPattern(t *testing.T) {
	if !versionRegex.MatchString(defaultVersion) {
		t.Errorf("defaultVersion %q does not match %s", defaultVersion, versionRegex)
	}
}

func TestGatewayHandles_TrimsAndDropsRepeats(t *testing.T) {
	got := gatewayHandles([]string{"edge", " edge ", "", "core", "edge"})
	want := []string{"edge", "core"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("gatewayHandles = %v, want %v", got, want)
	}
}
