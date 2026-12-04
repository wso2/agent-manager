/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { Box } from "@wso2/oxygen-ui";
import { AgentFlowScene, PageLayout } from "@agent-management-platform/views";
import { useAgentWizardReturn } from "../utils/useAgentWizardReturn";
import { NewAgentTypeCard } from "./NewAgentTypeCard";
import { NewAgentSampleCard } from "./NewAgentSampleCard";

// Size of each card's drawing: the same traffic-flow drawings as the project overview,
// one per hosting type, still until the card is hovered or focused.
const ILLUSTRATION_SIZE = 180;

interface NewAgentOptionsProps {
    onSelect: (option: 'new' | 'existing') => void;
    onSelectSample: (sampleId: string) => void;
}

export const NewAgentOptions = ({ onSelect, onSelectSample }: NewAgentOptionsProps) => {
    // Always offer a way out, even for a project with no agents yet.
    const { returnTo } = useAgentWizardReturn();

    const handleSelect = (type: string) => {
        onSelect(type as 'new' | 'existing');
    };

    return (
        <PageLayout
            title="Add a New Agent"
            description="Choose how you want to get started. You can deploy an agent on the platform or register an agent that already runs elsewhere."
            disableIcon
            backHref={returnTo}
            backLabel="Back"
        >
            <Box display="flex" flexDirection="column" gap={3} width={1}>
                {/* Side by side on a wide screen, equally wide; stacked below that. */}
                <Box
                    display="grid"
                    gridTemplateColumns={{ xs: "1fr", lg: "1fr 1fr" }}
                    gap={3}
                >
                    <NewAgentTypeCard
                        type="existing"
                        title="Externally-Hosted Agent"
                        subheader="Connect an existing agent running outside the platform and enable observability and governance."
                        renderIllustration={(animate) => (
                            <AgentFlowScene hosting="external" size={ILLUSTRATION_SIZE} paused={!animate} />
                        )}
                        ctaLabel="Register an agent"
                        onClick={handleSelect}
                    />
                    <NewAgentTypeCard
                        type="new"
                        title="Platform-Hosted Agent"
                        subheader="Deploy and manage agents with full lifecycle support, including built-in CI/CD, scaling, observability, and governance."
                        renderIllustration={(animate) => (
                            <AgentFlowScene hosting="internal" size={ILLUSTRATION_SIZE} paused={!animate} />
                        )}
                        ctaLabel="Deploy a new agent"
                        onClick={handleSelect}
                    />
                </Box>
                <NewAgentSampleCard onSelectSample={onSelectSample} />
            </Box>
        </PageLayout>
    );
};
