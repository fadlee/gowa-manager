import { useState } from 'react'
import { Plus, X } from 'lucide-react'
import { Button } from '../ui/button'
import { Input } from '../ui/input'

// GOWA treats an entry that starts with "@" as an address-space wildcard and
// anything else as an exact JID.
const WILDCARDS: { jid: string; label: string }[] = [
  { jid: '@g.us', label: 'All groups' },
  { jid: '@s.whatsapp.net', label: 'All personal chats' },
  { jid: '@lid', label: 'All LID chats' },
]

const WILDCARD_LABELS = new Map(WILDCARDS.map((wildcard) => [wildcard.jid, wildcard.label]))

// GOWA receives the list as one comma-separated flag, so an entry can hold no
// comma or space, and needs a server part after "@".
const JID_PATTERN = /^[^\s,@]*@[^\s,@]+$/

interface WebhookIgnoreJidsInputProps {
  value: string[] | undefined
  onChange: (jids: string[] | undefined) => void
}

export function WebhookIgnoreJidsInput({ value, onChange }: WebhookIgnoreJidsInputProps) {
  const jids = value ?? []
  const [draft, setDraft] = useState('')
  const [error, setError] = useState('')

  const setJids = (next: string[]) => onChange(next.length > 0 ? next : undefined)

  const addDraft = () => {
    // Accept a pasted comma- or space-separated list as well as a single JID.
    const entries = draft.split(/[\s,]+/).filter(Boolean)
    if (entries.length === 0) return
    const invalid = entries.find((entry) => !JID_PATTERN.test(entry))
    if (invalid) {
      setError(`"${invalid}" is not a JID. Use e.g. 628123456789@s.whatsapp.net, 1203630xxx@g.us or @g.us.`)
      return
    }
    setJids([...jids, ...entries.filter((entry, index) => !jids.includes(entry) && entries.indexOf(entry) === index)])
    setDraft('')
    setError('')
  }

  return (
    <div className="space-y-2">
      <div className="space-y-0.5">
        <label className="text-sm font-medium text-gray-700 dark:text-gray-300">Ignored chats</label>
        <p className="text-xs text-gray-500 dark:text-gray-400">
          Events from these chats or senders are not sent to the webhooks. Applies on top of the event filter above.
        </p>
      </div>

      {jids.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {jids.map((jid) => (
            <span
              key={jid}
              className="inline-flex items-center gap-1 rounded-full border border-gray-300 bg-white py-0.5 pl-2 pr-1 text-[11px] text-gray-700 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-300"
            >
              <span className="font-mono">{jid}</span>
              {WILDCARD_LABELS.has(jid) && <span className="text-gray-400">· {WILDCARD_LABELS.get(jid)}</span>}
              <button
                type="button"
                onClick={() => setJids(jids.filter((item) => item !== jid))}
                className="rounded-full p-0.5 hover:bg-gray-200 dark:hover:bg-gray-700"
                aria-label={`Stop ignoring ${jid}`}
              >
                <X className="h-3 w-3" />
              </button>
            </span>
          ))}
        </div>
      )}

      <div className="flex gap-2">
        <Input
          placeholder="628123456789@s.whatsapp.net or @g.us"
          value={draft}
          onChange={(e) => {
            setDraft(e.target.value)
            setError('')
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              addDraft()
            }
          }}
          aria-invalid={error !== ''}
          className="flex-1 font-mono text-sm"
        />
        <Button type="button" variant="outline" size="sm" onClick={addDraft} disabled={!draft.trim()}>
          <Plus className="mr-2 h-4 w-4" />
          Add
        </Button>
      </div>
      {error && <p className="text-xs text-red-600 dark:text-red-400">{error}</p>}

      <div className="flex flex-wrap items-center gap-1.5 text-xs">
        <span className="text-gray-500 dark:text-gray-400">Quick add:</span>
        {WILDCARDS.filter((wildcard) => !jids.includes(wildcard.jid)).map((wildcard) => (
          <button
            key={wildcard.jid}
            type="button"
            onClick={() => setJids([...jids, wildcard.jid])}
            className="inline-flex items-center gap-1 rounded-full border border-dashed border-gray-300 px-2 py-0.5 text-gray-600 hover:border-indigo-500 hover:text-indigo-700 dark:border-gray-600 dark:text-gray-300 dark:hover:border-indigo-400 dark:hover:text-indigo-300"
          >
            <Plus className="h-3 w-3" />
            {wildcard.label} <span className="font-mono text-gray-400">{wildcard.jid}</span>
          </button>
        ))}
      </div>
    </div>
  )
}
