/**
 * Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

// Prism-only entry keeps the highlight.js renderer out of the bundle; the reference loads the
// module declarations for these deep imports.
/// <reference types="react-syntax-highlighter" />

import { Alert, Box, IconButton, Tooltip } from "@wso2/oxygen-ui";
import { Copy as ContentCopy } from "@wso2/oxygen-ui-icons-react";
import { useState } from "react";
import { ConsoleAction, useTrack } from "@agent-management-platform/api-client";
import SyntaxHighlighter from "react-syntax-highlighter/dist/esm/prism";
import { materialOceanic } from "react-syntax-highlighter/dist/esm/styles/prism";

interface CodeBlockProps {
    /** What the block shows (and copies, unless copyCode is set). */
    code: string;
    /**
     * What the copy button copies, when it differs from what is shown: e.g. a
     * command whose secret the page shows hidden. Only `code` is rendered, so
     * this value reaches the page only if the browser refuses to copy it: the
     * block then shows that exact value, with a note, so it can be copied by
     * hand. A different copyCode stays hidden.
     */
    copyCode?: string;
    language?: string;
    showCopyButton?: boolean;
    /**
     * Identifies this block among its siblings, so only the one just copied
     * shows "Copied!". May be interpolated per item when a list renders several
     * blocks — which is exactly why it must not be used as the analytics label.
     */
    fieldId?: string;
    /**
     * Stable analytics label for this snippet, e.g. "token-curl". Must be a
     * constant: it becomes the snippet_type dimension, so an interpolated value
     * would export whatever it interpolates (a customer's provider or agent
     * name) and shard the metric one bucket per item. Defaults to fieldId,
     * which is safe only while that is itself a constant — pass this explicitly
     * whenever fieldId is not.
     */
    analyticsId?: string;
}

export const CodeBlock = ({
    code,
    copyCode,
    language = "bash",
    showCopyButton = true,
    fieldId = "code",
    analyticsId
}: CodeBlockProps) => {
    const [copiedField, setCopiedField] = useState<string | null>(null);
    // The hidden value the browser refused to copy. Only that exact value is shown, so a
    // later value (a new command with a new token) stays hidden until its own copy fails.
    const [refusedCopy, setRefusedCopy] = useState<string | null>(null);
    const { track } = useTrack();
    const revealed = copyCode !== undefined && refusedCopy === copyCode;

    const handleCopy = async () => {
        // The value of this click: a refusal that settles after copyCode changed
        // records the old value, which then matches nothing.
        const hidden = copyCode;
        try {
            await navigator.clipboard.writeText(hidden ?? code);
            setCopiedField(fieldId);
            // Which snippet was taken, never its contents — these blocks render
            // connection strings, setup commands and, on some pages, keys.
            track(ConsoleAction.CopySnippet, {
                snippet_type: analyticsId ?? fieldId,
                language,
            });
            setTimeout(() => setCopiedField(null), 2000);
        } catch {
            // Refused (no permission, or no clipboard on a plain-http page). A
            // block that shows its own text can still be selected; one with a
            // hidden copyCode shows it instead.
            if (hidden !== undefined) setRefusedCopy(hidden);
        }
    };

    return (
        <Box
            sx={{
                position: 'relative',
                borderRadius: 1,
                overflow: 'hidden',
                '& pre': {
                    margin: 0,
                    padding: 2,
                    borderRadius: 1,
                    fontSize: '0.875rem',
                }
            }}
        >
            {showCopyButton && (
                <Tooltip title={copiedField === fieldId ? 'Copied!' : 'Copy code'}>
                    <IconButton
                        onClick={handleCopy}
                        size="small"
                        sx={{
                            position: 'absolute',
                            right: 8,
                            top: 8,
                            zIndex: 1,
                            color: 'grey.400',
                        }}
                    >
                        <ContentCopy size={16} />
                    </IconButton>
                </Tooltip>
            )}
            <SyntaxHighlighter
                language={language}
                style={
                   materialOceanic
                }
                customStyle={{
                    margin: 0
                }}
            >
                {revealed ? copyCode : code}
            </SyntaxHighlighter>
            {revealed && (
                <Alert severity="warning" sx={{ mt: 1 }}>
                    Your browser did not allow copying. The full text is shown above, including
                    the part that was hidden: select it and copy it by hand.
                </Alert>
            )}
        </Box>
    );
};
