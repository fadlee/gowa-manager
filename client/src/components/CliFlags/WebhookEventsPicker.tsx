import { useState } from 'react'
import { AlertTriangle, Check } from 'lucide-react'
import { cn } from '../../lib/utils'

// Event names accepted by GOWA's --webhook-events. An empty selection means
// GOWA forwards every event except device.qr, so "All events" is stored as no selection.
const EVENT_GROUPS: { label: string; hint: string; events: string[] }[] = [
  { label: 'Message', hint: 'Incoming messages, reactions, edits, deletes and receipts', events: ['message', 'message.reaction', 'message.revoked', 'message.edited', 'message.deleted', 'message.ack'] },
  { label: 'Presence', hint: 'Typing and online status', events: ['chat_presence', 'presence'] },
  { label: 'Group', hint: 'Members, group info, joined groups', events: ['group.participants', 'group.info', 'group.joined'] },
  { label: 'Label', hint: 'WhatsApp Business labels', events: ['label.edit', 'label.association'] },
  { label: 'Chat', hint: 'Chats archived or unarchived (GOWA v10.11+)', events: ['chat.archive'] },
  { label: 'Newsletter', hint: 'Channels you follow', events: ['newsletter.joined', 'newsletter.left', 'newsletter.message', 'newsletter.mute'] },
  { label: 'Call', hint: 'Incoming and ended calls', events: ['call.offer', 'call.accept', 'call.reject', 'call.terminate'] },
  { label: 'Device', hint: 'Pairing, connection and ban status', events: ['device.paired', 'device.connected', 'device.disconnected', 'device.logged_out', 'device.temporary_ban', 'device.reachout_timelock'] },
  // On its own, so that "All" under Device does not select it: it has the live login code.
  { label: 'Login QR', hint: 'Live login codes (GOWA v10.10+)', events: ['device.qr'] },
]

const KNOWN_EVENTS = new Set(EVENT_GROUPS.flatMap((group) => group.events))

interface WebhookEventsPickerProps {
  value: string[] | undefined
  onChange: (events: string[] | undefined) => void
  hasActiveWebhook: boolean
}

export function WebhookEventsPicker({ value, onChange, hasActiveWebhook }: WebhookEventsPickerProps) {
  const selected = value ?? []
  // "Only selected" with nothing picked yet must stay open so the user can pick.
  const [customRequested, setCustomRequested] = useState(false)
  const isCustom = selected.length > 0 || customRequested

  // Keep events GOWA knows but this list doesn't (e.g. set via raw config) visible and removable.
  const otherEvents = selected.filter((event) => !KNOWN_EVENTS.has(event))
  const groups = otherEvents.length > 0
    ? [...EVENT_GROUPS, { label: 'Other', hint: 'Set outside this form', events: otherEvents }]
    : EVENT_GROUPS

  const setSelection = (next: string[]) => onChange(next.length > 0 ? next : undefined)

  const toggleEvent = (event: string) => {
    setSelection(selected.includes(event) ? selected.filter((item) => item !== event) : [...selected, event])
  }

  const toggleGroup = (events: string[], allSelected: boolean) => {
    setSelection(
      allSelected
        ? selected.filter((event) => !events.includes(event))
        : [...selected, ...events.filter((event) => !selected.includes(event))],
    )
  }

  const chooseMode = (custom: boolean) => {
    setCustomRequested(custom)
    if (!custom) onChange(undefined)
  }

  return (
    <div className="space-y-3 pt-2">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="space-y-0.5">
          <label className="text-sm font-medium text-gray-700 dark:text-gray-300">Webhook events</label>
          <p className="text-xs text-gray-500 dark:text-gray-400">
            Which events GOWA sends to every webhook URL above. Needs a GOWA version with <code className="font-mono">--webhook-events</code>.
            {' '}<code className="font-mono">device.qr</code> (GOWA v10.10+) is only sent when selected.
          </p>
        </div>
        <div className="inline-flex shrink-0 rounded-md bg-gray-200 p-0.5 text-xs font-medium dark:bg-gray-800" role="group" aria-label="Webhook event filter">
          {[
            { custom: false, label: 'All events' },
            { custom: true, label: 'Only selected' },
          ].map((option) => (
            <button
              key={option.label}
              type="button"
              aria-pressed={isCustom === option.custom}
              onClick={() => chooseMode(option.custom)}
              className={cn(
                'rounded px-2.5 py-1 transition-colors',
                isCustom === option.custom
                  ? 'bg-white text-indigo-700 shadow dark:bg-gray-950 dark:text-indigo-300'
                  : 'text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-white',
              )}
            >
              {option.label}
            </button>
          ))}
        </div>
      </div>

      {!hasActiveWebhook && (
        <p className="text-xs text-gray-500 dark:text-gray-400">No active webhook URL yet, so this filter has no effect until you add one.</p>
      )}

      {isCustom && (
        <>
          <div className="flex items-center justify-between text-xs">
            {selected.length === 0 ? (
              <span className="flex items-center gap-1.5 text-amber-700 dark:text-amber-400">
                <AlertTriangle className="h-3.5 w-3.5" />
                Pick at least one event. With none picked, GOWA sends all events except device.qr.
              </span>
            ) : (
              <span className="text-gray-600 dark:text-gray-300">
                <span className="font-semibold tabular-nums">{selected.length}</span> event{selected.length === 1 ? '' : 's'} selected
              </span>
            )}
            {selected.length > 0 && (
              <button
                type="button"
                onClick={() => onChange(undefined)}
                className="text-indigo-700 hover:underline dark:text-indigo-300"
              >
                Clear
              </button>
            )}
          </div>

          {selected.includes('device.qr') && (
            <p className="flex items-start gap-1.5 text-xs text-amber-700 dark:text-amber-400">
              <AlertTriangle className="mt-px h-3.5 w-3.5 shrink-0" />
              <span><code className="font-mono">device.qr</code> contains the live login code. Anyone who gets it can link their own WhatsApp account to this device. It goes to every active webhook URL above, so select it only if you trust them all.</span>
            </p>
          )}

          <div className="grid gap-2 md:grid-cols-2">
            {groups.map((group) => {
              const count = group.events.filter((event) => selected.includes(event)).length
              const allSelected = count === group.events.length
              return (
                <div key={group.label} className="space-y-2 rounded-md border border-gray-200 p-2.5 dark:border-gray-700">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <p className="text-xs font-semibold text-gray-800 dark:text-gray-100">
                        {group.label}
                        <span className="ml-1.5 font-normal tabular-nums text-gray-400">{count}/{group.events.length}</span>
                      </p>
                      <p className="text-[11px] text-gray-500 dark:text-gray-400">{group.hint}</p>
                    </div>
                    <button
                      type="button"
                      onClick={() => toggleGroup(group.events, allSelected)}
                      className="shrink-0 text-[11px] font-medium text-indigo-700 hover:underline dark:text-indigo-300"
                    >
                      {allSelected ? 'None' : 'All'}
                    </button>
                  </div>
                  <div className="flex flex-wrap gap-1.5" role="group" aria-label={`${group.label} events`}>
                    {group.events.map((event) => {
                      const active = selected.includes(event)
                      return (
                        <button
                          key={event}
                          type="button"
                          aria-pressed={active}
                          onClick={() => toggleEvent(event)}
                          className={cn(
                            'inline-flex items-center gap-1 rounded-full border px-2 py-0.5 font-mono text-[11px] transition-colors',
                            active
                              ? 'border-indigo-600 bg-indigo-600 text-white dark:border-indigo-400 dark:bg-indigo-500 dark:text-gray-950'
                              : 'border-gray-300 bg-white text-gray-700 hover:bg-gray-100 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-300 dark:hover:bg-gray-700',
                          )}
                        >
                          {active && <Check className="h-3 w-3" />}
                          {event}
                        </button>
                      )
                    })}
                  </div>
                </div>
              )
            })}
          </div>
        </>
      )}
    </div>
  )
}
