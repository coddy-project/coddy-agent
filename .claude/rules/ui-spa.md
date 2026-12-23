---
description: Embedded SPA implementation and design contract routing
paths:
  - "external/ui/**/*"
---

# Embedded UI (`external/ui`)

- Start with [`DESIGN.md`](../../DESIGN.md). Read only the relevant contract: [foundations](../../specs/ui/foundations.md), [layout](../../specs/ui/layout.md), [composer](../../specs/ui/composer.md), [transcript](../../specs/ui/transcript.md), [settings](../../specs/ui/settings.md), [workspace](../../specs/ui/workspace.md), or [components](../../specs/ui/components.md). Consult [implementation notes](../../specs/ui/implementation.md) for file ownership, state and regression tests. Update the owning spec when behavior changes.
- Keep the SCSS cascade in `src/styles.scss`, shared tokens in `_tokens.scss`, palettes in `themes/`, and component styles in their surface partial. Keep simplified mode last. Use theme tokens instead of hardcoded accents.
- Use the theme panel background for every modal at every width unless the user explicitly requests a different background. Apply `@include modal-panel` to the visible panel, not its scrim. In plain CSS use `--coddy-glass-panel-bg` and `--coddy-glass-panel-backdrop`. Keep permission prompts opaque over untrusted content. Check light, dark and simplified modes.
- Treat accessibility as behavior. Prefer native semantics, expose accurate names and state, support keyboard operation and visible focus, and verify reading order and the spoken result with a screen reader when available. Do not make non-interactive content a control just to add a discoverable action.
- Support people with low vision: keep text legible with sufficient contrast in every theme, never communicate state by color alone, and preserve content and operation at 200% zoom and narrow reflow without clipping or forcing horizontal scrolling. Respect reduced-motion preferences.
- Update all registered locale dictionaries together when user-facing copy changes. Keep browser geometry checks in a real browser as specified by the paired UI verification rule.
- Format touched SPA files with Prettier (`make ui-format-check` verifies the tree). After changing shipped UI sources, run `make build TAGS="http ui"` to rebuild embedded assets.
- Keep optimistic draft clearing reversible until the server accepts the turn. A failed send restores text and attachments and preserves the underlying error where safe.
