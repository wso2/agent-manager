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

/* eslint-disable max-len */
// [agent-model-binding] Agents calling Models is held for the next cut (the backend's
// consumers route and force updates are commented out too). Written for the merged Model
// document; on restore, read consumers with useListModelConsumers. Uncomment to restore.

export {};

// import { Alert, Link, ListingTable, Skeleton, Typography } from "@wso2/oxygen-ui";
// import { Link as RouterLink } from "react-router-dom";
// import type { ModelConsumerItem } from "@agent-management-platform/types";
// import { agentConfigurePath, ViewSectionCard } from "@agent-management-platform/shared-component";
//
// export interface UsedByCardProps {
//   orgId: string;
//   consumers: ModelConsumerItem[];
//   isLoading: boolean;
//   isError: boolean;
// }
//
// /** Agents whose model configurations call the Model (GET /models/{id}/consumers). */
// export function UsedByCard({ orgId, consumers, isLoading, isError }: UsedByCardProps) {
//   return (
//     <ViewSectionCard
//       title="Used by"
//       description="Agents whose model configurations call this model. Moving, undeploying or deleting the model is refused while any are listed."
//     >
//       {isLoading ? (
//         <Skeleton variant="rounded" height={80} />
//       ) : isError ? (
//         <Alert severity="error">The agents using this model could not be loaded.</Alert>
//       ) : consumers.length === 0 ? (
//         <Typography variant="body2" color="text.secondary">
//           No agent uses this model yet.
//         </Typography>
//       ) : (
//         <ListingTable.Container>
//           <ListingTable>
//             <ListingTable.Head>
//               <ListingTable.Row>
//                 <ListingTable.Cell>Agent</ListingTable.Cell>
//                 <ListingTable.Cell>Project</ListingTable.Cell>
//                 <ListingTable.Cell>Configuration</ListingTable.Cell>
//                 <ListingTable.Cell>Endpoint</ListingTable.Cell>
//               </ListingTable.Row>
//             </ListingTable.Head>
//             <ListingTable.Body>
//               {consumers.map((c) => (
//                 <ListingTable.Row
//                   key={`${c.projectName}/${c.consumerName}/${c.configurationName}`}
//                 >
//                   <ListingTable.Cell>
//                     <Link
//                       component={RouterLink}
//                       to={agentConfigurePath(orgId, c.projectName, c.consumerName)}
//                     >
//                       {c.consumerName}
//                     </Link>
//                   </ListingTable.Cell>
//                   <ListingTable.Cell>{c.projectName}</ListingTable.Cell>
//                   <ListingTable.Cell>
//                     <Typography variant="body2" component="code">
//                       {c.configurationName}
//                     </Typography>
//                   </ListingTable.Cell>
//                   <ListingTable.Cell>
//                     <Typography variant="body2" component="code">
//                       {c.endpointName}
//                     </Typography>
//                   </ListingTable.Cell>
//                 </ListingTable.Row>
//               ))}
//             </ListingTable.Body>
//           </ListingTable>
//         </ListingTable.Container>
//       )}
//     </ViewSectionCard>
//   );
// }
