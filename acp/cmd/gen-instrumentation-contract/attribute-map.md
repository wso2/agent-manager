# Span attribute-read map

Per-kind catalog of every attribute key the observability module reads in
[`controller/acp.go`](../../modules/observability/controller/acp.go), grouped by the
function that reads that kind.

The `gen-instrumentation-contract` tool turns this into JSON Schema bundles
under `test/instrumentation-matrix/contracts/traceloop/v1/`. Edit `contract.go`,
not this file, when the module's reads change — this file is the rationale
record; `contract.go` is the source of truth that codegen reads.

## Read semantics

The module is **lenient**: it reads every attribute as a string
(`store.StringAttrs`) and leaves the corresponding `AmpAttributes` field empty
when absent. So nothing in the schema is "required or the module crashes."
`required` in the generated schemas means one of:

- **Classification trigger** — a key the `is<Kind>` discriminator needs to
  set, otherwise this span gets classified as `unknown` and the wrong parser
  runs (or none does).
- **Downstream-consumer essential** — an attribute that evaluators, the
  Console renderer, or token-cost aggregation will be visibly broken without.
  Token usage on LLM spans is the canonical example.

Everything else is `properties` with a `type:` but not `required`.

## LLM (`setLLM`)

| Key | Read for | Required? |
| --- | --- | --- |
| `gen_ai.operation.name` | classification (`isLLM` checks `{chat, completion, text_completion}`) | **yes** |
| `gen_ai.request.model` | fallback for `LLMData.Model` when response model absent | **yes** (a model name is needed downstream) |
| `gen_ai.response.model` | preferred `LLMData.Model` | no |
| `gen_ai.system` / `gen_ai.provider.name` | `LLMData.Vendor` (via `vendor`) | **one of** (`VendorAnyOf` in `contract.go`) |
| `gen_ai.request.temperature` | `LLMData.Temperature` | no |
| `gen_ai.usage.input_tokens` (+ legacy `prompt_tokens`) | `LLMTokenUsage.InputTokens` | **yes** (cost) |
| `gen_ai.usage.output_tokens` (+ legacy `completion_tokens`) | `LLMTokenUsage.OutputTokens` | **yes** (cost) |
| `gen_ai.usage.cache_read_input_tokens` | `LLMTokenUsage.CacheReadInputTokens` | no |

**Vendor convention note.** The OTel GenAI semconv renamed `gen_ai.system` to
`gen_ai.provider.name` in mid-2025. The module's `vendor` helper reads the
legacy key first and falls back to the current key, so older instrumentation
versions and Traceloop 0.60+ both populate `Vendor` correctly. The schema's
`VendorAnyOf` requires at least one of the two keys to be present — surfaced as
a finding by the Phase 1 matrix run.

## Embedding (`setEmbedding`)

| Key | Read for | Required? |
| --- | --- | --- |
| `gen_ai.operation.name` | classification (`isEmbedding` checks `{embeddings, embedding}`) | **yes** |
| `gen_ai.request.model` / `gen_ai.response.model` | `EmbeddingData.Model` | **one of** (`EmbeddingModelAnyOf` in `contract.go`) |
| `gen_ai.system` / `gen_ai.provider.name` | `EmbeddingData.Vendor` (via `vendor`) | no — intentionally not required (F-006: Traceloop's LlamaIndex embedding omits vendor) |
| `gen_ai.usage.*` | `EmbeddingData.TokenUsage` | no |
| `gen_ai.embedding.dimension` | classification fallback only | no |

## Tool (`setTool`, `toolInput`, `toolOutput`)

| Key | Read for | Required? |
| --- | --- | --- |
| `traceloop.entity.name` / `tool.name` / `tool_name` / `function.name` / `gen_ai.tool.name` | `ToolData.Name` (one of) | **yes** (one of) |
| `traceloop.entity.input` / `function.arguments` / `gen_ai.tool.arguments` / `gen_ai.input.messages` | tool input | no |
| `traceloop.entity.output` / `function.result` / `gen_ai.tool.output` / `gen_ai.output.messages` | tool output | no |
| `gen_ai.tool.status` | `SpanStatus.Error` (via `spanStatus`) | no |

Schema's `required` lists none of the name keys directly (JSON Schema
`required` is AND-only without `anyOf`); the codegen tool emits the name keys as
an `anyOf` block.

## Retriever (`retrieverData`)

| Key | Read for | Required? |
| --- | --- | --- |
| `db.system.name` / `db.system` | `RetrieverData.VectorDB` (one of) | **yes** (one of) |
| `db.collection.name` | `RetrieverData.Collection` | no |
| `db.vector.query.top_k` | `RetrieverData.TopK` | no |

## Rerank

The module reads no rerank-specific attributes. Rerank spans are classified
by `traceloop.span.kind == "rerank"` (or by `isRerank`) and are otherwise left
unenriched.
For now the schema is permissive — no required attributes beyond the envelope.

## Agent (`setAgent`; `setCrewAIAgent` for CrewAI)

| Key | Read for | Required? |
| --- | --- | --- |
| `gen_ai.input.messages` | `AmpAttributes.Input` (preferred) | no |
| `gen_ai.output.messages` | `AmpAttributes.Output` (preferred) | no |
| `traceloop.entity.input` / `.output` | input/output fallback | no |
| `gen_ai.agent.name` | `AgentData.Name` | no |
| `gen_ai.agent.tools` | `AgentData.Tools` (JSON-string) | no |
| `gen_ai.request.model` | `AgentData.Model` | no |
| `gen_ai.system` / `gen_ai.provider.name` | `AgentData.Framework` (via `vendor`) | no (typed property only) |
| `crewai.agent.max_iter` | `AgentData.MaxIter` | no |
| `gen_ai.conversation.id` | `AgentData.ConversationID` | no |

## Chain (`setChain`)

Reads only input/output (`traceloop.entity.input` / `.output`); no
chain-specific required attributes. Schema is permissive beyond the envelope.

## CrewAI task (`setCrewAITask`)

| Key | Read for | Required? |
| --- | --- | --- |
| `crewai.task.name` | `CrewAITaskData.Name` | no — CrewAI sends no task name (F-002) |
| `crewai.task.description` | `CrewAITaskData.Description` | **yes** |
| `crewai.task.tools` | `CrewAITaskData.Tools` (JSON-string) | no |
| `traceloop.entity.output` | task output | no |

## Resource attributes (process-level, not span-attribute)

| Key | Required? | Note |
| --- | --- | --- |
| `service.name` | **yes** | Used by every downstream renderer; ACP injects it automatically. |
