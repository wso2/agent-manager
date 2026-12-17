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

import React, { type ReactNode } from "react";
import { Box, Button, Stack, Typography } from "@wso2/oxygen-ui";
import { ArrowLeft } from "@wso2/oxygen-ui-icons-react";
import { Link } from "react-router-dom";

interface TemplatesHeaderProps {
  title?: string;
  /** Chips beside the title: the template's kind, or who manages it. */
  badges?: ReactNode;
  description?: string;
  /** Shown above the title on the create and detail pages. */
  back?: { to: string; label: string };
}

export const TemplatesHeader: React.FC<TemplatesHeaderProps> = ({
  title = "LLM provider templates",
  description = "Describe an LLM provider the platform doesn't ship with, so your teams can add providers on it.",
  badges,
  back,
}) => (
  <Box sx={{ mb: 3 }}>
    {back && (
      <Button
        component={Link}
        to={back.to}
        variant="text"
        startIcon={<ArrowLeft size={16} />}
        sx={{ mb: 1, ml: -1 }}
      >
        {back.label}
      </Button>
    )}
    <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
      <Typography variant="h5">{title}</Typography>
      {badges}
    </Stack>
    {description && (
      <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
        {description}
      </Typography>
    )}
  </Box>
);

export default TemplatesHeader;
