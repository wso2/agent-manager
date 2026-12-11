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

import { Button } from "@wso2/oxygen-ui";
import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import { useSearchParams } from "react-router-dom";

/** Opens the agent setup drawer (API key and connection details) via its search param. */
const SETUP_SEARCH_PARAM = "setup";

/** Opens the agent setup drawer, which the agent overview shows for `?setup=true`. */
export function ViewApiKeyButton({ variant = "text" }: { variant?: "text" | "outlined" }) {
  const [, setSearchParams] = useSearchParams();
  const open = () =>
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set(SETUP_SEARCH_PARAM, "true");
        return next;
      },
      { replace: true },
    );
  return (
    <Button
      variant={variant}
      size="small"
      startIcon={<KeyRound size={16} />}
      onClick={open}
      sx={variant === "outlined" ? { borderRadius: 999 } : undefined}
    >
      View API key
    </Button>
  );
}
