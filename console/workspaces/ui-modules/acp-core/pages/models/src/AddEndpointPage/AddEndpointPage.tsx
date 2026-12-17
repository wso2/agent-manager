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

 
// [model-endpoint-pages] Creating and editing model endpoints is held for the next cut: the
// gateways provision the default endpoint, and these pages are not routed. Written for the merged
// Model document (security, transformers and placement in the spec); on restore, save the core
// fields with useCreateModelEndpoint/useUpdateModelEndpoint and the rest with
// useUpdateModelEndpointGatewayConfig. Uncomment to restore.

export {};

// import { useParams } from "react-router-dom";
// import { EndpointForm } from "../EndpointForm/EndpointForm";
// import { useModelsAccess } from "../hooks/useModelsData";
// import { endpointsPath } from "../utils/paths";
// import { ResourceLoadState } from "../subComponents/ResourceLoadState";
//
// export function AddEndpointPage() {
//   const { orgId = "" } = useParams<{ orgId: string }>();
//   const { canWrite } = useModelsAccess();
//   if (!canWrite) {
//     return (
//       <ResourceLoadState
//         title="Add endpoint"
//         backHref={endpointsPath(orgId)}
//         backLabel="Back to Model endpoints"
//         isLoading={false}
//         forbidden="You can't add endpoints"
//       />
//     );
//   }
//   return <EndpointForm orgId={orgId} />;
// }
//
// export default AddEndpointPage;
