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

/// <reference types="vitest" />
import { defineConfig } from "vite";
import { configDefaults } from "vitest/config";
import react from "@vitejs/plugin-react";
import { coverage } from "../../../vitest.coverage";

export default defineConfig({
  plugins: [react()],
  test: {
    // tsc emits compiled tests into dist/; Vitest 4 no longer skips it by default.
    exclude: [...configDefaults.exclude, "dist/**"],
    coverage,
    globals: true,
    environment: "jsdom",
    setupFiles: ["./setupTests.ts", "../../../vitest.jsdom-storage.ts"],
    server: {
      deps: {
        // oxygen-ui's dist imports prismjs subpaths without file extensions
        // and @mui/x-data-grid imports raw .css, neither of which Node's
        // native ESM loader accepts; route them through Vite's resolver.
        inline: ["@wso2/oxygen-ui", "@mui/x-data-grid"],
      },
    },
  },
});
