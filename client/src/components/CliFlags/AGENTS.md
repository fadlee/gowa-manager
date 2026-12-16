# CLI Flags UI – AGENTS (`client/src/components/CliFlags`)

## 1. Identity

- **Responsibility**: controls for an instance's GOWA CLI flags (`CliFlags` in `client/src/types/index.ts`), grouped into sections.
- **Sections** are defined in `client/src/lib/settingsSections.ts` (`FLAG_SECTIONS`: id, title, description, the flag keys each owns). Every `CliFlags` key belongs to exactly one section; a test checks this.
  - `access` → `BasicAuthSection.tsx`
  - `webhooks` → `WebhooksSection.tsx` (URLs, secret, `WebhookEventsPicker`, `WebhookIgnoreJidsInput`, include-outgoing switch)
  - `messaging` → `MessagingSection.tsx` (auto reply, auto mark read)
  - `system` → `SystemSection.tsx` (device name / `os`, read-only base path, account validation, debug)

## 2. Entry points (`index.tsx`)

- `CliFlagsSection({ section, flags, onChange })` renders one section. Used by the instance Settings tab (`components/instance-detail/SettingsSection.tsx`), which adds section navigation, the save bar, the unsaved-changes guard and the command preview.
- `CliFlagsComponent({ flags, onChange })` stacks all sections with headings, for forms without navigation (`EditInstanceDialog`).
- Sections receive `updateFlag(key, value)`; use `updateFlags(partial)` when one action changes several keys (stale-closure bug otherwise).

## 3. Adding a flag

1. Go: `internal/instances/config.go` (`CLIFlags`, `FlagsToArgs`, `flagsFromRaw`, `mergeFlags`, `flagsToRaw`) plus a test. Send a flag newer GOWA versions added only when it is set, so older binaries keep starting.
2. TS: `CliFlags` type, the owning section's `keys` in `FLAG_SECTIONS`, and the control in that section component.
3. Docs: `docs/gowa-cli-flags.md`.

## 4. Gotchas

- Store "off"/empty as `undefined`, not `''` or `[]`, so the saved config stays clean (`changedFlagKeys` treats them as equal anyway).
- `basePath` is set by the server from the instance key on every save; the UI only shows it.
- Basic Auth and webhook URL inputs auto-add on blur; keep that consistent.
