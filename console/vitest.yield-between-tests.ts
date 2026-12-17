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

import { setImmediate as nodeSetImmediate } from "node:timers";
import { afterEach } from "vitest";

// Lets the worker handle messages between tests. Tests that never wait on a timer run back to
// back without returning to the event loop, so on a slow runner a long file can keep Vitest's
// own replies waiting past its 60s limit. The run then fails with `Timeout calling
// "onTaskUpdate"` although every test passed.

// Kept from before any test fakes the timers.
const realSetImmediate = nodeSetImmediate;

afterEach(() => new Promise<void>((resolve) => void realSetImmediate(() => resolve())));
