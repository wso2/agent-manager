/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import React from "react";
import { Box, Button, Typography } from "@wso2/oxygen-ui";
import { ArrowLeft } from "@wso2/oxygen-ui-icons-react";
import { Link } from "react-router-dom";

interface TemplatesHeaderProps {
  title?: string;
  description?: string;
  /** Shown above the title on the create and detail pages. */
  back?: { to: string; label: string };
}

export const TemplatesHeader: React.FC<TemplatesHeaderProps> = ({
  title = "LLM provider templates",
  description = "Define reusable configurations for LLM providers: where usage and model names are read from responses, and the defaults a new provider starts with.",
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
    <Typography variant="h5">{title}</Typography>
    {description && (
      <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
        {description}
      </Typography>
    )}
  </Box>
);

export default TemplatesHeader;
