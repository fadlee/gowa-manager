import type { CliFlags } from '../types'

export type FlagSectionId = 'access' | 'webhooks' | 'messaging' | 'system'
export type SettingsSectionId = FlagSectionId | 'danger'

export interface FlagSection {
  id: FlagSectionId
  title: string
  description: string
  keys: (keyof CliFlags)[]
}

// Every CliFlags key belongs to exactly one section, so a change always
// shows up on the section that holds its control.
export const FLAG_SECTIONS: FlagSection[] = [
  { id: 'access', title: 'Access', description: "Who can call this instance's GOWA API.", keys: ['basicAuth'] },
  {
    id: 'webhooks',
    title: 'Webhooks',
    description: 'Where GOWA sends WhatsApp events, and which ones.',
    keys: ['webhooks', 'disabledWebhooks', 'webhookSecret', 'webhookEvents', 'webhookIgnoreJids', 'webhookIncludeOutgoing'],
  },
  { id: 'messaging', title: 'Messaging', description: 'How the instance handles incoming chats on its own.', keys: ['autoReply', 'autoMarkRead'] },
  { id: 'system', title: 'System', description: 'How GOWA identifies itself and runs.', keys: ['os', 'accountValidation', 'debug', 'basePath'] },
]

// An empty list or text sends no flag to GOWA, same as leaving it unset.
function normalized(value: unknown): string | undefined {
  if (value === undefined || value === null || value === '') return undefined
  if (Array.isArray(value) && value.length === 0) return undefined
  return JSON.stringify(value)
}

/** The flag keys whose value differs between the saved and the draft flags. */
export function changedFlagKeys(saved: CliFlags, draft: CliFlags): (keyof CliFlags)[] {
  const keys = new Set([...Object.keys(saved), ...Object.keys(draft)] as (keyof CliFlags)[])
  return [...keys].filter((key) => normalized(saved[key]) !== normalized(draft[key]))
}

/** How many of the changed keys belong to each section. */
export function changesBySection(changed: (keyof CliFlags)[]): Record<FlagSectionId, number> {
  const counts: Record<FlagSectionId, number> = { access: 0, webhooks: 0, messaging: 0, system: 0 }
  for (const section of FLAG_SECTIONS) {
    counts[section.id] = changed.filter((key) => section.keys.includes(key)).length
  }
  return counts
}
