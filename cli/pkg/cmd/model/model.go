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

package model

import (
	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
)

// kind tells the commands both groups share (delete, detach, deploy,
// export) which resource they act on.
type kind int

const (
	kindModel kind = iota
	kindEndpoint
)

// noun is the kind as messages name it.
func (k kind) noun() string {
	if k == kindEndpoint {
		return "model endpoint"
	}
	return "Model"
}

// group is the command group of the kind.
func (k kind) group() string {
	if k == kindEndpoint {
		return "model-endpoint"
	}
	return "model"
}

// NewModelCmd builds the `model` command group.
func NewModelCmd(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "model",
		Short:   "Manage the Models in your organization",
		Aliases: []string{"models"},
		Long: "A Model is the name clients send in `model`. LLM provider targets serve it, through the model " +
			"endpoints it names (the built-in openai endpoint when it names none). Placing it on gateways " +
			"('amctl model deploy') is the AI Gateway's part.",
	}
	cmd.AddCommand(NewModelListCmd(f))
	cmd.AddCommand(NewModelShowCmd(f))
	cmd.AddCommand(NewModelCreateCmd(f))
	cmd.AddCommand(NewModelUpdateCmd(f))
	cmd.AddCommand(newDeleteCmd(f, kindModel))
	cmd.AddCommand(newDetachCmd(f, kindModel))
	cmd.AddCommand(newDeployCmd(f, kindModel))
	cmd.AddCommand(newExportCmd(f, kindModel))
	return cmd
}

// NewModelEndpointCmd builds the `model-endpoint` command group.
func NewModelEndpointCmd(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "model-endpoint",
		Short:   "Manage the model endpoints in your organization",
		Aliases: []string{"model-endpoints"},
		Long: "A model endpoint is an API clients call to reach Models, at its context path on each gateway it is " +
			"placed on. The built-in endpoint openai is provisioned by every gateway that serves Models and " +
			"cannot be created, changed or deleted.",
	}
	cmd.AddCommand(NewEndpointListCmd(f))
	cmd.AddCommand(NewEndpointShowCmd(f))
	cmd.AddCommand(NewEndpointCreateCmd(f))
	cmd.AddCommand(NewEndpointUpdateCmd(f))
	cmd.AddCommand(newDeleteCmd(f, kindEndpoint))
	cmd.AddCommand(newDetachCmd(f, kindEndpoint))
	cmd.AddCommand(newDeployCmd(f, kindEndpoint))
	cmd.AddCommand(newExportCmd(f, kindEndpoint))
	cmd.AddCommand(NewAPIKeyCmd(f))
	return cmd
}
