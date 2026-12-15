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

package aihub

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// ListingMatch is the revision of a listing that a change is based on (If-Match, If-None-Match). The change is
// refused with ErrListingChanged when the listing is at another one by now, so one editor can't save over another
// unnoticed. The zero value asks for nothing.
type ListingMatch struct {
	// Revision is the updatedAt of the draft or, while there is no draft, of the published listing.
	Revision *time.Time
	// None asks that there is neither a draft nor a published listing.
	None bool
}

func (m ListingMatch) isSet() bool { return m.None || m.Revision != nil }

// check compares the match with the listing as it is now, nil for none.
func (m ListingMatch) check(current *Publication) error {
	switch {
	case m.None && current != nil:
		return ErrListingChanged
	case m.Revision != nil && (current == nil || !current.UpdatedAt.Equal(*m.Revision)):
		return ErrListingChanged
	}
	return nil
}

// conflict turns the error of a listing that changed or went while it was being saved into ErrListingChanged when
// the caller asked for a revision, and returns any other error as it is.
func (m ListingMatch) conflict(err error) error {
	if m.isSet() && (errors.Is(err, httpx.ErrConflict) || errors.Is(err, ErrDraftNotFound) ||
		errors.Is(err, gorm.ErrRecordNotFound)) {
		return ErrListingChanged
	}
	return err
}

// listingMatch reads the request's If-Match (a listing's ETag) and If-None-Match (only *).
func listingMatch(r *http.Request) (ListingMatch, error) {
	var m ListingMatch
	if v := strings.TrimSpace(r.Header.Get("If-Match")); v != "" {
		quoted := len(v) > 2 && v[0] == '"' && v[len(v)-1] == '"'
		at, err := time.Parse(time.RFC3339Nano, strings.Trim(v, `"`))
		if !quoted || err != nil {
			return m, fmt.Errorf("%w: If-Match must be a listing's ETag, its updatedAt in double quotes", httpx.ErrInvalidInput)
		}
		m.Revision = &at
	}
	if v := strings.TrimSpace(r.Header.Get("If-None-Match")); v != "" {
		if v != "*" || m.Revision != nil {
			return m, fmt.Errorf("%w: If-None-Match must be * and sent without If-Match", httpx.ErrInvalidInput)
		}
		m.None = true
	}
	return m, nil
}

// writeRevision sets the ETag a caller bases its next change on.
func writeRevision(w http.ResponseWriter, updatedAt time.Time) {
	w.Header().Set("ETag", `"`+updatedAt.UTC().Format(time.RFC3339Nano)+`"`)
}
