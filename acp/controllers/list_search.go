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

package controllers

import (
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/wso2/agent-manager/acp/pkg/httpx"
	"github.com/wso2/agent-manager/acp/pkg/logger"
)

// maxListSearchLength is the longest search text a list takes (the spec's maxLength).
const maxListSearchLength = 100

// parseListSearch reads a list's search parameter. When it is too long it writes
// the 400 and returns ok false. op names the operation in the log.
func parseListSearch(w http.ResponseWriter, r *http.Request, op string) (search string, ok bool) {
	search = r.URL.Query().Get("search")
	if utf8.RuneCountInString(search) > maxListSearchLength {
		logger.GetLogger(r.Context()).Debug(op+": search parameter too long", "length", utf8.RuneCountInString(search))
		httpx.WriteErrorResponse(w, http.StatusBadRequest,
			fmt.Sprintf("Invalid search parameter: must be at most %d characters", maxListSearchLength))
		return "", false
	}
	return search, true
}
