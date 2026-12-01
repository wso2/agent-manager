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

interface StepNumberBadgeProps {
    stepNumber: number;
}

/** Numbered circle badge labeling an ordered setup step (TokenGenerationStep). */
export const StepNumberBadge = ({ stepNumber }: StepNumberBadgeProps) => (
    <Box
        sx={{
            width: 20,
            height: 20,
            borderRadius: "50%",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            bgcolor: (theme) => theme.palette.primary.main,
            color: "primary.contrastText",
        }}
    >
        <Typography variant="body2" fontWeight={600}>
            {stepNumber}
        </Typography>
    </Box>
);
