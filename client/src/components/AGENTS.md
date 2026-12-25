# Components – AGENTS (`client/src/components`)

## 1. Layout

- `workspace/` – the main view: `InstanceSidebar`, `InstanceTable`, `InstanceSummary`, and `InstanceDetailPanel` with its tabs. Shared row logic (filters, sorting, labels) is in `workspace/model.ts`, small shared UI in `workspace/primitives.tsx`.
- `instance-detail/` – the content of each detail tab (`OverviewSection`, `SettingsSection`, `LogsSection`, …).
- `CliFlags/` – controls for GOWA flags; see [CliFlags/AGENTS.md](CliFlags/AGENTS.md).
- `ui/` – primitives (button, dialog, select, …) built on Radix and Tailwind.
- Top level: dialogs and app-wide pieces (`CreateInstanceDialog`, `VersionSelector`, `CommandPalette`, `UserMenu`, `LoginPage`).

## 2. Conventions

- Instance status and lifecycle actions come from `src/lib/instanceHealth.ts` (`useInstanceStatuses`, `useInstanceActions`). Do not poll or mutate per component.
- Ask before a destructive action with `ConfirmDialog` from `workspace/primitives.tsx`.
- Compose `ui/` primitives and `cn()`; do not add another UI library.
- Detail tabs other than Overview, WhatsApp login and GOWA admin are loaded with `lazy()` in `InstanceDetailPanel.tsx`. Import a new heavy tab the same way.
