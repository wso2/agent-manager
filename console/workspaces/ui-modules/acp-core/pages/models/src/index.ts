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

// Page components of the Models package. plugin.ts reaches them only through
// import() so they stay out of the shell's main chunk.
export { ModelsPage } from "./ModelsPage/ModelsPage";
export { AddModelPage } from "./AddModelPage/AddModelPage";
export { EditModelPage } from "./EditModelPage/EditModelPage";
export { ModelViewPage } from "./ModelViewPage/ModelViewPage";
export { EndpointViewPage } from "./EndpointViewPage/EndpointViewPage";

// [model-endpoint-pages] Creating and editing model endpoints is held for the next cut.
// export { AddEndpointPage } from "./AddEndpointPage/AddEndpointPage";
// export { EditEndpointPage } from "./EditEndpointPage/EditEndpointPage";
