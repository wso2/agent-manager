// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package models

import "encoding/json"

// GatewayMessageCostReport is the type of the websocket message in which a gateway reports its
// running cost totals.
const GatewayMessageCostReport = "cost.report"

// MaxCostReportRows is the most rows one cost.report message may carry.
const MaxCostReportRows = 500

// MaxCostSourceLen is the most characters the source of a cost row may have (a UUID is 36).
const MaxCostSourceLen = 64

// CostReportMessage is the payload of a cost.report message: totals, not increments, and a gateway
// sends all of them again when it connects. Rows stay raw so that a bad row is skipped on its own
// and never rejects the message.
type CostReportMessage struct {
	Rows []json.RawMessage `json:"rows"`
}
