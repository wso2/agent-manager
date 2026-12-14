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

package gwsvc

// The messages of the feature's errors: short, generic and fixed per kind of problem, like the
// platform's other errors ("Invalid input"). They carry no value and no name; where the problem
// is, is the error's Field (additionalData.field). The same texts as the Agent Control Plane's
// on the main branch.
const (
	msgBudget       = "Budget is invalid"
	msgName         = "Name is invalid"
	msgDescription  = "Description is invalid"
	msgStatus       = "Status is invalid"
	msgLabel        = "Label is invalid"
	msgLabels       = "Labels are invalid"
	msgText         = "Text is invalid"
	msgOrg          = "Organization is invalid"
	msgKey          = "Budget key is invalid"
	msgAmount       = "Amount is invalid"
	msgPeriod       = "Period is invalid"
	msgAction       = "Action is invalid"
	msgBlockPoint   = "Block point is invalid"
	msgSplit        = "Limit split is invalid"
	msgFilter       = "Filter is invalid"
	msgFilters      = "Filters are invalid"
	msgExemption    = "Exemption is invalid"
	msgExemptions   = "Exemptions are invalid"
	msgThresholds   = "Warning percentages are invalid"
	msgChannels     = "Notification channels are invalid"
	msgAnnotations  = "Annotations are invalid"
	msgExpression   = "CEL expression is invalid"
	msgQuery        = "Query is invalid"
	msgCSV          = "CSV file is invalid"
	msgChange       = "Budget change is invalid"
	msgExists       = "Budget already exists"
	msgNotFound     = "Budget not found"
	msgNameRepeated = "Name is repeated"

	// msgUnsupported is the one message only this branch has: a consumer type gateways cannot identify.
	msgUnsupported = "Consumer type is not supported"
)
