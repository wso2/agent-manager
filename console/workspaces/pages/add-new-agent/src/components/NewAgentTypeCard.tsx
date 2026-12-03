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

import { useState } from "react";
import {
  Box,
  Typography,
  Form,
} from "@wso2/oxygen-ui";
import { ArrowRight } from "@wso2/oxygen-ui-icons-react";

interface NewAgentTypeCardProps {
  type: string;
  title: string;
  subheader: string;
  /** The card's illustration; `animate` is true while the card is hovered or focused. */
  renderIllustration: (animate: boolean) => React.ReactNode;
  ctaLabel: string;
  onClick: (type: string) => void;
}

export const NewAgentTypeCard = (props: NewAgentTypeCardProps) => {
  const { type, title, subheader, renderIllustration, ctaLabel, onClick } = props;
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  const handleClick = () => {
    onClick(type);
  };

  return (
    <Form.CardButton
      onClick={handleClick}
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      onFocus={(event: React.FocusEvent<HTMLElement>) =>
        setFocused(event.currentTarget.matches(":focus-visible"))
      }
      onBlur={() => setFocused(false)}
      sx={{
        width: "100%",
        p: 3,
        gap: { xs: 2, sm: 3 },
        // Illustration on the left, text beside it; stacked on a narrow screen.
        flexDirection: { xs: "column", sm: "row" },
        alignItems: { xs: "center", sm: "stretch" },
        // The CTA pill below is purely visual (a real <button> can't nest inside
        // this CardButton's own <button>), so it fills in on hover/focus of the
        // whole card, not on its own hover — clicking anywhere still does the same thing.
        "&:hover .cta-pill, &:focus-visible .cta-pill": {
          bgcolor: "primary.main",
          color: "primary.contrastText",
        },
      }}
    >
      <Box sx={{ display: "flex", flexShrink: 0, maxWidth: "100%" }}>
        {renderIllustration(hovered || focused)}
      </Box>
      <Box
        sx={{
          display: "flex",
          flexDirection: "column",
          flex: 1,
          minWidth: 0,
          gap: 1,
          py: { sm: 1 },
        }}
      >
        <Typography variant="h4">{title}</Typography>
        <Typography variant="body2" color="text.secondary">
          {subheader}
        </Typography>
        {/* The call to action sits at the bottom right, whatever the text's length. */}
        <Box display="flex" justifyContent="flex-end" mt="auto" pt={2}>
          <Box
            component="span"
            className="cta-pill"
            sx={{
              display: "inline-flex",
              alignItems: "center",
              justifyContent: "center",
              gap: 1,
              px: 3,
              py: 1,
              borderRadius: 999,
              border: "1px solid",
              borderColor: "primary.main",
              color: "primary.main",
              fontWeight: 700,
              whiteSpace: "nowrap",
              transition: "background-color 0.15s ease, color 0.15s ease",
            }}
          >
            {ctaLabel}
            <ArrowRight size={16} />
          </Box>
        </Box>
      </Box>
    </Form.CardButton>
  );
};
