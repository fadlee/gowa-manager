import { Input } from '../ui/input'
import { Switch } from '../ui/switch'
import type { CliFlags } from '../../types'

interface MessagingSectionProps {
  flags: CliFlags
  updateFlag: (key: keyof CliFlags, value: any) => void
}

export function MessagingSection({ flags, updateFlag }: MessagingSectionProps) {
  return (
    <div className="space-y-6">
      <div className="space-y-2">
        <div className="space-y-0.5">
          <label htmlFor="auto-reply" className="text-sm font-medium text-gray-700 dark:text-gray-300">Auto reply message</label>
          <p className="text-xs text-gray-500 dark:text-gray-400">Sent automatically in reply to incoming messages. Leave empty to turn it off.</p>
        </div>
        <Input
          id="auto-reply"
          placeholder="Thanks for your message, we will reply soon."
          value={flags.autoReply || ''}
          onChange={(e) => updateFlag('autoReply', e.target.value || undefined)}
        />
      </div>

      <div className="flex items-start justify-between gap-4">
        <div className="space-y-0.5">
          <label htmlFor="auto-mark-read" className="text-sm font-medium text-gray-700 dark:text-gray-300">Auto mark read</label>
          <p className="text-xs text-gray-500 dark:text-gray-400">Mark incoming messages as read as they arrive.</p>
        </div>
        <Switch
          id="auto-mark-read"
          checked={flags.autoMarkRead ?? false}
          onCheckedChange={(checked) => updateFlag('autoMarkRead', checked)}
        />
      </div>
    </div>
  )
}
