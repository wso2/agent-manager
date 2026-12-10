# AMP Lite design

AMP Lite is Choreo Agent Manager without OpenChoreo: external agents only, one hidden `default` environment per organization, and one database as the source of truth. It is a development preview and not production-ready.

It ships as one image with two distributions: `amp` (the core plus every first-party module; it installs the AI Gateway at first boot) and `amp-core` (the core alone). The console is embedded in the binary and served from the API port. Releases also carry `amp` as archives for Linux, macOS and Windows; [deployments/standalone/image](../../deployments/standalone/image) builds the image from them on another base image.

| File | What it is |
|---|---|
| [database-schema.md](database-schema.md) | Target database schema, rules and decisions |
| [modules.md](modules.md) | Core and modules: what goes where, writing a module, operating modules |
| [ai-gateway.md](ai-gateway.md) | The AI Gateway module: how it runs on the module contract, its settings, and how the default gateway registers itself |
| [observability.md](observability.md) | Traces: the observability module's control part and data plane, the bundled ClickHouse for development and your own for real installs, sending and reading traces, read tokens, how agent keys are checked, turning it off |
| [architecture.png](architecture.png) | Architecture diagram |
| [architecture.drawio](architecture.drawio) | Same diagram, editable in draw.io / diagrams.net |
| [architecture.html](architecture.html) | HTML render of the architecture diagram |
| [data-model.png](data-model.png) | Data model in plain language: main tables, what they hold and how they relate |
| [data-model.html](data-model.html) | HTML render of the data model |
| [src/](src) | Generators for all of the above |

![AMP Lite architecture](architecture.png)

![AMP Lite data model](data-model.png)

## Editing the diagrams

The diagrams are generated, so edit the generators and re-render:

- `src/architecture_gen.py` writes `architecture.drawio` and `architecture.html` from one layout; logos come from `src/logos.json`.
- `src/data_model_gen.py` writes `data-model.html`.
- `src/er_gen.py` renders the core tables of `agent-manager-service/db_migrations/schema/001_baseline.yaml` into the Mermaid diagram in [`agent-manager-service/docs/database-er.md`](../../agent-manager-service/docs/database-er.md).
- `src/render.sh` runs all three (architecture, data model and the core ER doc) and takes the PNGs with headless Chrome (set `CHROME` if it is not at the macOS default path).
- `src/render.sh --check` needs only python3: it fails when `architecture.drawio`, `architecture.html` or `database-er.md` differs from what its generator writes, and, through `src/table_check.py`, when the data model has no card for a table of the core's or a module's schema (or shows a table no schema has). The data model is drawn by hand, so a new table needs a card in `src/data_model_gen.py`. The Docs PR Checks workflow runs it on every pull request that touches `docs/amp-lite`, the schema YAML files or `database-er.md`.

```bash
docs/amp-lite/src/render.sh
```

A quick change can also be made in `architecture.drawio` directly, but the next `render.sh` run overwrites it and `render.sh --check` fails until the generator carries the change too.
