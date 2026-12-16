import type { CliFlags } from '../../types'
import { FLAG_SECTIONS, type FlagSectionId } from '../../lib/settingsSections'
import { BasicAuthSection } from './BasicAuthSection'
import { WebhooksSection } from './WebhooksSection'
import { MessagingSection } from './MessagingSection'
import { SystemSection } from './SystemSection'

interface CliFlagsSectionProps {
  section: FlagSectionId
  flags: CliFlags
  onChange: (flags: CliFlags) => void
  // The instance's selected GOWA version, used to warn when it needs Basic Auth.
  gowaVersion?: string
}

// CliFlagsSection renders the controls of one settings section.
export function CliFlagsSection({ section, flags, onChange, gowaVersion }: CliFlagsSectionProps) {
  const updateFlag = (key: keyof CliFlags, value: any) => {
    onChange({ ...flags, [key]: value })
  }

  // Update multiple flags atomically in a single onChange call.
  // Use this when a single user action must change more than one field,
  // e.g. removing a webhook also needs to prune it from disabledWebhooks.
  // Calling updateFlag twice in a row would hit a stale-closure bug because
  // `flags` here only updates on the next render, so the second call would
  // overwrite the first.
  const updateFlags = (updates: Partial<CliFlags>) => {
    onChange({ ...flags, ...updates })
  }

  switch (section) {
    case 'access':
      return <BasicAuthSection flags={flags} updateFlag={updateFlag} gowaVersion={gowaVersion} />
    case 'webhooks':
      return <WebhooksSection flags={flags} updateFlag={updateFlag} updateFlags={updateFlags} />
    case 'messaging':
      return <MessagingSection flags={flags} updateFlag={updateFlag} />
    case 'system':
      return <SystemSection flags={flags} updateFlag={updateFlag} />
  }
}

interface CliFlagsProps {
  flags: CliFlags
  onChange: (flags: CliFlags) => void
  gowaVersion?: string
}

// CliFlagsComponent stacks every section, for forms without section navigation.
export function CliFlagsComponent({ flags, onChange, gowaVersion }: CliFlagsProps) {
  return (
    <div className="space-y-8">
      {FLAG_SECTIONS.map((section) => (
        <section key={section.id} className="space-y-4">
          <div>
            <h3 className="text-base font-semibold text-gray-900 dark:text-white">{section.title}</h3>
            <p className="text-xs text-gray-500 dark:text-gray-400">{section.description}</p>
          </div>
          <CliFlagsSection section={section.id} flags={flags} onChange={onChange} gowaVersion={gowaVersion} />
        </section>
      ))}
    </div>
  )
}
