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

import React from 'react';
import { Box, Typography } from '@wso2/oxygen-ui';

export const LLMProvidersComponent: React.FC = () => {

  return (
    <Box sx={{ p: 3 }}>
      <Typography variant="h5" gutterBottom>
        Component-level LLM Provider management
      </Typography>
      <Typography variant="body1" color="text.secondary">
        This is an empty placeholder view for managing LLM providers at the component level.
      </Typography>
    </Box>
  );
};

export default LLMProvidersComponent;

