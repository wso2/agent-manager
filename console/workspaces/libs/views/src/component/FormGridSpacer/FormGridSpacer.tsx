/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { Grid } from "@wso2/oxygen-ui";

export interface FormGridSpacerProps {
  /** Columns (of 12) to leave empty at xl. Defaults to a single short field's width. */
  columns?: 4 | 8;
}

/**
 * Fills the rest of a form row at xl so the next field starts on a new row: forms keep at
 * most two short fields per row, and short fields are 4 columns wide there.
 */
export function FormGridSpacer({ columns = 4 }: FormGridSpacerProps) {
  return <Grid size={{ xl: columns }} sx={{ display: { xs: "none", xl: "block" } }} />;
}
