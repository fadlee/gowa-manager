import { Lock } from 'lucide-react'
import { Input } from '../ui/input'
import { Switch } from '../ui/switch'
import type { CliFlags } from '../../types'

interface SystemSectionProps {
  flags: CliFlags
  updateFlag: (key: keyof CliFlags, value: any) => void
}

export function SystemSection({ flags, updateFlag }: SystemSectionProps) {
  return (
    <div className="space-y-6">
      <div className="grid gap-6 md:grid-cols-2">
        <div className="space-y-2">
          <div className="space-y-0.5">
            <label htmlFor="device-name" className="text-sm font-medium text-gray-700 dark:text-gray-300">Device name</label>
            <p className="text-xs text-gray-500 dark:text-gray-400">Shown under Linked devices in WhatsApp on the phone.</p>
          </div>
          <Input
            id="device-name"
            placeholder="GowaManager"
            value={flags.os || ''}
            onChange={(e) => updateFlag('os', e.target.value || undefined)}
          />
        </div>

        {/* The server sets the base path from the instance key on every save. */}
        <div className="space-y-2">
          <div className="space-y-0.5">
            <span className="text-sm font-medium text-gray-700 dark:text-gray-300">Base path</span>
            <p className="text-xs text-gray-500 dark:text-gray-400">Set automatically from the instance key.</p>
          </div>
          <div className="flex h-10 items-center gap-2 rounded-md border border-gray-200 bg-gray-100 px-3 font-mono text-sm text-gray-600 dark:border-gray-700 dark:bg-gray-800 dark:text-gray-300">
            <Lock className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            {flags.basePath || 'Set when saved'}
          </div>
        </div>
      </div>

      <div className="flex items-start justify-between gap-4">
        <div className="space-y-0.5">
          <label htmlFor="account-validation" className="text-sm font-medium text-gray-700 dark:text-gray-300">Account validation</label>
          <p className="text-xs text-gray-500 dark:text-gray-400">Check that phone numbers are on WhatsApp before sending to them. GOWA v10.6 and newer ignore this setting.</p>
        </div>
        <Switch
          id="account-validation"
          checked={flags.accountValidation ?? true}
          onCheckedChange={(checked) => updateFlag('accountValidation', checked)}
        />
      </div>

      <div className="flex items-start justify-between gap-4">
        <div className="space-y-0.5">
          <label htmlFor="debug-logging" className="text-sm font-medium text-gray-700 dark:text-gray-300">Debug logging</label>
          <p className="text-xs text-gray-500 dark:text-gray-400">Write detailed logs, shown in the Logs tab.</p>
        </div>
        <Switch
          id="debug-logging"
          checked={flags.debug ?? false}
          onCheckedChange={(checked) => updateFlag('debug', checked)}
        />
      </div>
    </div>
  )
}
