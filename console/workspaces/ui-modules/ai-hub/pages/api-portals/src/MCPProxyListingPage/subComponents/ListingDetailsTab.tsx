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

import { useEffect, useRef, useState } from "react";
import {
  alpha,
  Autocomplete,
  Avatar,
  Box,
  Chip,
  FormControl,
  FormHelperText,
  FormLabel,
  Grid,
  IconButton,
  InputAdornment,
  Stack,
  Switch,
  TextField,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Camera, ChevronDown, Info, Trash2, X } from "@wso2/oxygen-ui-icons-react";
import { TextInput } from "@agent-management-platform/views";
import {
  MAX_DESCRIPTION,
  MAX_DISPLAY_NAME,
  MAX_URL,
  MAX_VERSION,
  THUMBNAIL_TYPES,
  type ListingDetails,
} from "../listing";
import { nearLimit } from "../../apiPortalSetup";

export interface ListingDetailsErrors {
  displayName?: string;
  version?: string;
  description?: string;
  productionUrl?: string;
  sandboxUrl?: string;
  cardUrl?: string;
}

/** The fields whose problem shows once the user leaves them, not while they type. */
export type ListingBlurField = "displayName" | "version" | "productionUrl" | "sandboxUrl";

/** An agent's Card URL field: where A2A clients read its Agent Card. */
export interface ListingCardUrlField {
  value: string;
  onChange?: (next: string) => void;
  /** Called when the user leaves the field. */
  onBlur?: () => void;
  /** Where the card is read now, offered for the field. */
  offered?: string;
}

interface ListingDetailsTabProps {
  value: ListingDetails;
  onChange: (next: ListingDetails) => void;
  /** Called when the user leaves a field. */
  onBlurField?: (field: ListingBlurField) => void;
  errors: ListingDetailsErrors;
  /** The gateway URL the item is served on, offered for the production URL, once known. */
  gatewayUrl?: string;
  /** The thumbnail shown, or null for none. */
  thumbnail: Blob | null;
  /** Called with a picked image; without it the thumbnail can't be changed. */
  onThumbnailPick?: (file: File) => void;
  onThumbnailRemove?: () => void;
  /** Why the last picked image was refused. */
  thumbnailError?: string;
  disabled: boolean;
  /** What is listed, as the texts name it: "MCP proxy" (default) or "agent". */
  itemNoun?: string;
  /** What gatewayUrl is, shown beside it: "Gateway" (default), or "Agent" when served directly. */
  offeredLabel?: string;
  /** Shows a Card URL field below the production URL (agents). */
  cardUrl?: ListingCardUrlField;
  /** Publishing needs a production URL (agents): its label drops "(optional)" and says so. */
  productionUrlRequired?: boolean;
}

/** A Blob as an object URL that lives as long as the Blob is shown. */
function useObjectUrl(blob: Blob | null): string | undefined {
  const [url, setUrl] = useState<string>();
  useEffect(() => {
    // Made here, not while rendering: an effect run again needs a new one for the one it revoked.
    const made = blob ? URL.createObjectURL(blob) : undefined;
    setUrl(made);
    return () => {
      if (made) URL.revokeObjectURL(made);
    };
  }, [blob]);
  return url;
}

interface UrlFieldProps {
  id: string;
  label: string;
  value: string;
  onChange: (next: string) => void;
  onBlur?: () => void;
  /** The gateway URL to pick; any other URL can be typed. */
  gatewayUrl?: string;
  /** What gatewayUrl is, shown beside it. */
  optionLabel?: string;
  placeholder?: string;
  helperText?: string;
  error?: string;
  disabled: boolean;
}

/**
 * A URL field as on the API Control Plane's publish page: typed, cleared, or
 * picked from the gateway URL.
 */
function UrlField({
  id,
  label,
  value,
  onChange,
  onBlur,
  gatewayUrl,
  optionLabel = "Gateway",
  placeholder,
  helperText,
  error,
  disabled,
}: UrlFieldProps) {
  const [open, setOpen] = useState(false);
  const options = gatewayUrl ? [gatewayUrl] : [];
  // Keeps focus in the input while a button inside it is pressed.
  const keepFocus = (e: React.MouseEvent) => e.preventDefault();
  return (
    <FormControl fullWidth disabled={disabled} error={!!error}>
      <FormLabel htmlFor={id}>{label}</FormLabel>
      <Autocomplete
        id={id}
        freeSolo
        disableClearable
        forcePopupIcon={false}
        filterOptions={(urls) => urls}
        options={options}
        open={open && options.length > 0 && !disabled}
        onOpen={() => setOpen(true)}
        onClose={() => setOpen(false)}
        inputValue={value}
        value={value}
        onInputChange={(_e, next) => onChange(next)}
        disabled={disabled}
        renderOption={({ key, ...props }, url) => (
          <Box component="li" key={key} {...props}>
            <Stack direction="row" spacing={1.5} alignItems="center" sx={{ width: "100%", minWidth: 0 }}>
              <Typography
                variant="body2"
                sx={{ flex: 1, minWidth: 0, fontFamily: "monospace", overflowWrap: "anywhere" }}
              >
                {url}
              </Typography>
              <Chip size="small" variant="outlined" label={optionLabel} />
            </Stack>
          </Box>
        )}
        renderInput={(params) => (
          <TextField
            {...params}
            onBlur={onBlur}
            placeholder={placeholder}
            error={!!error}
            slotProps={{
              htmlInput: { ...params.inputProps, maxLength: MAX_URL, "aria-describedby": `${id}-help` },
              input: {
                ...params.InputProps,
                sx: { fontFamily: "monospace" },
                endAdornment: !disabled && (
                  <InputAdornment position="end">
                    {value !== "" && (
                      <IconButton
                        size="small"
                        aria-label={`Clear ${label}`}
                        onMouseDown={keepFocus}
                        onClick={() => onChange("")}
                      >
                        <X size={16} />
                      </IconButton>
                    )}
                    {options.length > 0 && (
                      <IconButton
                        size="small"
                        aria-label={`Show ${optionLabel.toLowerCase()} URLs for ${label}`}
                        onMouseDown={keepFocus}
                        onClick={() => setOpen((o) => !o)}
                      >
                        <ChevronDown size={16} />
                      </IconButton>
                    )}
                  </InputAdornment>
                ),
              },
            }}
          />
        )}
      />
      <FormHelperText id={`${id}-help`}>{error ?? helperText ?? " "}</FormHelperText>
    </FormControl>
  );
}

/**
 * Name, version, description, thumbnail, production and sandbox URLs and agent
 * visibility of the listing: the API Control Plane's Details tab, for MCP
 * proxies and agents.
 */
export function ListingDetailsTab({
  value,
  onChange,
  onBlurField,
  errors,
  gatewayUrl,
  thumbnail,
  onThumbnailPick,
  onThumbnailRemove,
  thumbnailError,
  disabled,
  itemNoun = "MCP proxy",
  offeredLabel,
  cardUrl,
  productionUrlRequired = false,
}: ListingDetailsTabProps) {
  const fileInput = useRef<HTMLInputElement>(null);
  const thumbnailUrl = useObjectUrl(thumbnail);
  const initial = (value.displayName.trim() || "M").charAt(0).toUpperCase();
  return (
    <Grid container spacing={2}>
      {/* As the API Control Plane: the thumbnail opens the Name / Version row. */}
      <Grid size={{ xs: 12, md: "auto" }} sx={{ display: "flex" }}>
        <Box
          sx={{
            alignSelf: "flex-start",
            height: 72,
            mt: { md: 3 },
            position: "relative",
            width: 72,
            "&:hover .thumbnail-overlay, &:focus-within .thumbnail-overlay": { opacity: 1 },
          }}
        >
          <Avatar
            variant="rounded"
            src={thumbnailUrl}
            alt="Thumbnail"
            imgProps={{ style: { objectFit: "contain" } }}
            sx={{
              bgcolor: thumbnailUrl ? "background.paper" : "primary.light",
              color: "primary.contrastText",
              fontSize: 28,
              height: "100%",
              width: "100%",
            }}
          >
            {initial}
          </Avatar>
          {onThumbnailPick && !disabled && (
            <>
              <Box
                className="thumbnail-overlay"
                sx={(theme) => ({
                  alignItems: "center",
                  bgcolor: alpha(theme.palette.common.black, 0.5),
                  borderRadius: 1,
                  display: "flex",
                  gap: 0.5,
                  inset: 0,
                  justifyContent: "center",
                  opacity: 0,
                  position: "absolute",
                  transition: "opacity 150ms ease",
                })}
              >
                <Tooltip title={`${thumbnail ? "Change" : "Add"} thumbnail: PNG or JPEG, at most 2 MB`}>
                  <IconButton
                    size="small"
                    aria-label={thumbnail ? "Change thumbnail" : "Add thumbnail"}
                    onClick={() => fileInput.current?.click()}
                    sx={{ color: "common.white" }}
                  >
                    <Camera size={18} />
                  </IconButton>
                </Tooltip>
                {thumbnail && onThumbnailRemove && (
                  <Tooltip title="Remove thumbnail">
                    <IconButton
                      size="small"
                      aria-label="Remove thumbnail"
                      onClick={onThumbnailRemove}
                      sx={{ color: "common.white" }}
                    >
                      <Trash2 size={18} />
                    </IconButton>
                  </Tooltip>
                )}
              </Box>
              <input
                ref={fileInput}
                type="file"
                accept={THUMBNAIL_TYPES.join(",")}
                hidden
                aria-label="Thumbnail image"
                data-testid="listing-thumbnail-input"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  e.target.value = "";
                  if (file) onThumbnailPick(file);
                }}
              />
            </>
          )}
        </Box>
      </Grid>
      <Grid size={{ xs: 12, md: "grow" }}>
        <TextInput
          label="Name"
          placeholder="e.g. GitHub MCP server"
          value={value.displayName}
          onChange={(e) => onChange({ ...value, displayName: e.target.value })}
          onBlur={() => onBlurField?.("displayName")}
          error={!!errors.displayName}
          helperText={errors.displayName}
          maxLength={MAX_DISPLAY_NAME}
          hideCharacterCount={!nearLimit(value.displayName, MAX_DISPLAY_NAME)}
          disabled={disabled}
        />
      </Grid>
      <Grid size={{ xs: 12, md: 3 }}>
        <TextInput
          label="Version"
          placeholder="e.g. v1"
          value={value.version}
          onChange={(e) => onChange({ ...value, version: e.target.value })}
          onBlur={() => onBlurField?.("version")}
          error={!!errors.version}
          helperText={errors.version}
          maxLength={MAX_VERSION}
          hideCharacterCount={!nearLimit(value.version, MAX_VERSION)}
          disabled={disabled}
        />
      </Grid>
      {thumbnailError && (
        <Grid size={{ xs: 12 }}>
          <Typography variant="caption" color="error" display="block" role="alert">
            {thumbnailError}
          </Typography>
        </Grid>
      )}
      <Grid size={{ xs: 12, xl: 8 }}>
        <TextInput
          label="Description (optional)"
          placeholder={`What this ${itemNoun} does, in one or two sentences.`}
          value={value.description}
          onChange={(e) => onChange({ ...value, description: e.target.value })}
          error={!!errors.description}
          helperText={errors.description}
          maxLength={MAX_DESCRIPTION}
          hideCharacterCount={!nearLimit(value.description, MAX_DESCRIPTION)}
          multiline
          minRows={3}
          disabled={disabled}
        />
      </Grid>
      <Grid size={{ xs: 12, xl: 8 }}>
        <UrlField
          id="listing-production-url"
          label={productionUrlRequired ? "Production URL" : "Production URL (optional)"}
          helperText={productionUrlRequired ? "Needed to publish" : undefined}
          value={value.productionUrl}
          onChange={(next) => onChange({ ...value, productionUrl: next })}
          onBlur={() => onBlurField?.("productionUrl")}
          gatewayUrl={gatewayUrl}
          optionLabel={offeredLabel}
          placeholder="e.g. https://api.example.com"
          error={errors.productionUrl}
          disabled={disabled}
        />
      </Grid>
      {cardUrl && (
        <Grid size={{ xs: 12, xl: 8 }}>
          <UrlField
            id="listing-card-url"
            label="Agent Card URL (optional)"
            value={cardUrl.value}
            onChange={(next) => cardUrl.onChange?.(next)}
            onBlur={cardUrl.onBlur}
            gatewayUrl={cardUrl.offered}
            optionLabel={offeredLabel}
            placeholder="e.g. https://api.example.com/.well-known/agent-card.json"
            helperText="Where A2A clients read the agent's card. The AI Hub shows it."
            error={errors.cardUrl}
            disabled={disabled || !cardUrl.onChange}
          />
        </Grid>
      )}
      <Grid size={{ xs: 12, xl: 8 }}>
        <UrlField
          id="listing-sandbox-url"
          label="Sandbox URL (optional)"
          value={value.sandboxUrl}
          onChange={(next) => onChange({ ...value, sandboxUrl: next })}
          onBlur={() => onBlurField?.("sandboxUrl")}
          placeholder="e.g. https://sandbox.example.com"
          error={errors.sandboxUrl}
          disabled={disabled}
        />
      </Grid>
      <Grid size={{ xs: 12 }}>
        <Stack direction="row" spacing={1} alignItems="center">
          <Typography
            component="label"
            htmlFor="listing-agent-visibility"
            color={disabled ? "text.disabled" : "text.primary"}
          >
            Make this {itemNoun} discoverable by AI agents
          </Typography>
          <Tooltip
            title={`Lets agents in the AI Hub discover and call this ${itemNoun} on behalf of users.`}
          >
            <Box sx={{ color: "text.secondary", display: "flex" }} aria-label="About agent discovery">
              <Info size={16} />
            </Box>
          </Tooltip>
          <Switch
            id="listing-agent-visibility"
            checked={value.agentVisible}
            onChange={(e) => onChange({ ...value, agentVisible: e.target.checked })}
            disabled={disabled}
          />
        </Stack>
      </Grid>
    </Grid>
  );
}
