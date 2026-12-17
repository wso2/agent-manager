/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

/// <reference types="vitest" />
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { coverage } from "../../../../../vitest.coverage";

export default defineConfig({
  plugins: [react()],
  test: {
    coverage,
    globals: true,
    environment: "jsdom",
    setupFiles: [
      "./setupTests.tsx",
      "../../../../../vitest.jsdom-storage.ts",
      "../../../../../vitest.yield-between-tests.ts",
    ],
    // Oxygen's packages import their own CSS, which Node can't load: let Vite process them.
    server: {
      deps: {
        inline: ["@wso2/oxygen-ui", "@wso2/oxygen-ui-icons-react", "@mui/x-data-grid"],
      },
    },
  },
});
