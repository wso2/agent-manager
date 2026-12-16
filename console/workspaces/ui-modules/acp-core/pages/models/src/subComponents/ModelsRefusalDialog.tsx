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

 
// [agent-model-binding] Agents calling Models is held for the next cut (the backend's
// consumers route and force updates are commented out too). Written for the merged Model
// document; on restore, read consumers with useListModelConsumers. Uncomment to restore.

export {};

// import type { ReactNode } from "react";
// import {
//   Button,
//   Dialog,
//   DialogActions,
//   DialogContent,
//   DialogTitle,
//   Stack,
//   Typography,
// } from "@wso2/oxygen-ui";
// import type { EndpointModelIssue } from "@agent-management-platform/types";
// import { EndpointModelsList } from "./RefusalAlert";
//
// export interface ModelsRefusalDialogProps {
//   open: boolean;
//   title: string;
//   intro: ReactNode;
//   models: EndpointModelIssue[];
//   hint?: ReactNode;
//   displayNames?: Record<string, string>;
//   onClose: () => void;
// }
//
// /** A refusal that can't be overridden: the Models in the way and why, with Cancel only. */
// export function ModelsRefusalDialog({
//   open,
//   title,
//   intro,
//   models,
//   hint,
//   displayNames,
//   onClose,
// }: ModelsRefusalDialogProps) {
//   return (
//     <Dialog
//       open={open}
//       onClose={onClose}
//       aria-labelledby="models-refusal-title"
//       maxWidth="sm"
//       fullWidth
//     >
//       <DialogTitle id="models-refusal-title">{title}</DialogTitle>
//       <DialogContent>
//         <Stack spacing={1.5}>
//           <Typography variant="body2">{intro}</Typography>
//           <EndpointModelsList models={models} displayNames={displayNames} />
//           {hint && (
//             <Typography variant="body2" color="text.secondary">
//               {hint}
//             </Typography>
//           )}
//         </Stack>
//       </DialogContent>
//       <DialogActions sx={{ justifyContent: "flex-start", px: 3, pb: 2 }}>
//         <Button variant="contained" onClick={onClose}>
//           Cancel
//         </Button>
//       </DialogActions>
//     </Dialog>
//   );
// }
