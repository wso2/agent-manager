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

package context

import (
	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/cmd/context/instance"
	"github.com/wso2/agent-manager/cli/pkg/cmd/context/org"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

func NewContextCmd(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "context",
		Short: "View and manage CLI context (instances, organizations)",
	}
	cmd.AddCommand(NewShowCmd(f))
	cmd.AddCommand(instance.NewInstanceCmd(f))
	cmd.AddCommand(org.NewOrgCmd(f))
	cmd.AddCommand(NewLinkCmd(f))
	cmd.AddCommand(NewUnlinkCmd(f))
	return cmd
}
