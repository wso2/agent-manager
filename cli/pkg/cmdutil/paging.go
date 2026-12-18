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
	"math"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

// Page sizes of the list commands. MaxPageLimit is the spec's maximum on the
// limit query of the org-level lists (LLM providers, Models, model endpoints).
const (
	DefaultPageLimit = 50
	MaxPageLimit     = 100
)

// Page is the --limit and --offset of a list command.
type Page struct {
	Limit  int
	Offset int
}

// AddPageFlags registers --limit and --offset on a list command.
func AddPageFlags(cmd *cobra.Command, p *Page) {
	cmd.Flags().IntVar(&p.Limit, "limit", DefaultPageLimit, fmt.Sprintf("Maximum number of items to list (1 to %d)", MaxPageLimit))
	cmd.Flags().IntVar(&p.Offset, "offset", 0, "Number of items to skip")
}

// Validate refuses a limit outside 1..MaxPageLimit, or an offset that is
// negative or too large for the API, before any request.
func (p Page) Validate() error {
	var v []string
	if p.Limit < 1 || p.Limit > MaxPageLimit {
		v = append(v, fmt.Sprintf("--limit must be between 1 and %d", MaxPageLimit))
	}
	if p.Offset < 0 {
		v = append(v, "--offset must not be negative")
	} else if p.Offset > math.MaxInt32 {
		v = append(v, fmt.Sprintf("--offset must be at most %d", math.MaxInt32))
	}
	if len(v) > 0 {
		return FlagErrors(v)
	}
	return nil
}

// Query returns the limit and offset as the API's query values.
func (p Page) Query() (*int32, *int32) {
	limit, offset := int32(p.Limit), int32(p.Offset)
	return &limit, &offset
}

// PrintMore tells a table reader, on stderr, that items lie beyond the page,
// and the --offset that lists them. It says nothing when the response carries
// no total, since a short page alone does not prove the list ended.
func PrintMore(ios *iostreams.IOStreams, p Page, shown int, pg *amsvc.Pagination) {
	if pg == nil || pg.Total == nil {
		return
	}
	total := int(*pg.Total)
	next := p.Offset + shown
	if shown == 0 || next >= total {
		return
	}
	fmt.Fprintf(ios.ErrOut, "Showing %d-%d of %d; use --offset %d for more.\n", p.Offset+1, next, total, next)
}
