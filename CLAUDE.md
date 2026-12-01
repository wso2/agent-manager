## Skill routing

When the user's request matches an available skill, invoke it via the Skill tool. When in doubt, invoke the skill.

Key routing rules:
- Product ideas/brainstorming → invoke /office-hours
- Strategy/scope → invoke /plan-ceo-review
- Architecture → invoke /plan-eng-review
- REST endpoint/resource/operation changes in agent-manager-service → invoke /add-api-resource
- Design system/plan review → invoke /design-consultation or /plan-design-review
- Full review pipeline → invoke /autoplan
- Bugs/errors → invoke /investigate
- QA/testing site behavior → invoke /qa or /qa-only
- Code review/diff check → invoke /review
- Visual polish → invoke /design-review
- Ship/deploy/PR → invoke /ship or /land-and-deploy
- Save progress → invoke /context-save
- Resume context → invoke /context-restore
- Author a backlog-ready spec/issue → invoke /spec

## Oxygen UI

For Oxygen UI component guidelines and patterns, see [.claude/oxygen-ui/](.claude/oxygen-ui/) (`components.md`, `patterns.md`, `theming.md`, `migration.md`).

For console UI/UX rules (page actions, create/edit pages, listings, empty states, forms), see [console/UX_GUIDELINES.md](console/UX_GUIDELINES.md).

## License headers

New and modified source files use the Choreo Labs Apache 2.0 header, not the WSO2 one (single year for new files, a created–modified year range for modified ones) — see [AGENTS.md](AGENTS.md#license-headers) for the exact text and the `agent-manager-service` Go exception.
