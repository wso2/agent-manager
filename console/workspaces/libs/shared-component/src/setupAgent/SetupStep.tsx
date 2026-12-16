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

import { Box, Typography } from "@wso2/oxygen-ui";
import { CommandBlock } from "../components";
import { StepNumberBadge } from "./StepNumberBadge";

interface SetupStepProps {
  stepNumber: number;
  title: string;
  code: string;
  /** A constant naming the step in copy analytics, such as "install". */
  fieldId: string;
  description?: string;
}

/** One numbered step of the Set up agent drawer: a title, a command and a note. */
export const SetupStep = ({ stepNumber, title, code, fieldId, description }: SetupStepProps) => (
  <Box display="flex" gap={1} flexDirection="column">
    <Box display="flex" alignItems="center" gap={1}>
      <StepNumberBadge stepNumber={stepNumber} />
      <Typography variant="body1">{title}</Typography>
    </Box>
    <CommandBlock display={code} copyLabel={title} analyticsId={fieldId} />
    {description && (
      <Typography variant="body2" color="textSecondary">
        {description}
      </Typography>
    )}
  </Box>
);
