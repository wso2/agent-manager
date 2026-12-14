## Skill routing

When the user's request matches an available skill, invoke it via the Skill tool. When in doubt, invoke the skill.

Key routing rules:
- Product ideas/brainstorming → invoke /office-hours
- Strategy/scope → invoke /plan-ceo-review
- Architecture → invoke /plan-eng-review
- REST endpoint/resource/operation changes in agent-manager-service → invoke /add-api-resource
- Naming or renaming a permission, scope, module resource or module audit action → invoke /name-permissions-and-scopes
- Choosing or writing tests for a change → invoke /add-tests
- Adding or changing an AI gateway artifact kind, or importing what a gateway creates → invoke /add-dp-to-cp-sync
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

For Oxygen UI component guidelines and patterns, see [console/.ai/oxygen-ui/](console/.ai/oxygen-ui/) (`components.md`, `patterns.md`, `theming.md`, `migration.md`).

For console UI/UX rules (page actions, create/edit pages, listings, empty states, forms), see [console/UX_GUIDELINES.md](console/UX_GUIDELINES.md).
