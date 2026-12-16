import { useState } from 'react'
import { X, Plus, AlertTriangle, Eye, EyeOff, RefreshCw } from 'lucide-react'
import { Button } from '../ui/button'
import { Input } from '../ui/input'
import { Switch } from '../ui/switch'
import type { CliFlags } from '../../types'
import { generateSecret } from '../../lib/utils'
import { WebhookEventsPicker } from './WebhookEventsPicker'
import { WebhookIgnoreJidsInput } from './WebhookIgnoreJidsInput'

interface WebhooksSectionProps {
  flags: CliFlags
  updateFlag: (key: keyof CliFlags, value: any) => void
  updateFlags: (updates: Partial<CliFlags>) => void
}

export function WebhooksSection({ flags, updateFlag, updateFlags }: WebhooksSectionProps) {
  const [newWebhook, setNewWebhook] = useState('')

  const addWebhook = (e?: React.MouseEvent | React.KeyboardEvent) => {
    e?.preventDefault()
    if (newWebhook.trim()) {
      const webhooks = flags.webhooks || []
      const newWebhooks = [...webhooks, newWebhook.trim()]
      updateFlag('webhooks', newWebhooks)
      setNewWebhook('')
    }
  }

  const handleWebhookBlur = () => {
    // Auto-add on blur if there's content
    if (newWebhook.trim()) {
      addWebhook()
    }
  }

  const isWebhookDisabled = (webhook: string) => (flags.disabledWebhooks || []).includes(webhook)

  const toggleWebhook = (webhook: string, enabled: boolean) => {
    const disabledWebhooks = flags.disabledWebhooks || []
    if (enabled) {
      updateFlag('disabledWebhooks', disabledWebhooks.filter((disabledWebhook) => disabledWebhook !== webhook))
      return
    }

    if (!disabledWebhooks.includes(webhook)) {
      updateFlag('disabledWebhooks', [...disabledWebhooks, webhook])
    }
  }

  const removeWebhook = (index: number, e: React.MouseEvent) => {
    e.preventDefault()
    const webhooks = flags.webhooks || []
    const webhookToRemove = webhooks[index]
    // Update both fields atomically in a single onChange call.
    // Two separate updateFlag calls would race: the second call spreads from
    // the stale `flags` closure (still containing the removed webhook), so the
    // first call's webhooks change would be silently reverted.
    updateFlags({
      webhooks: webhooks.filter((_, i) => i !== index),
      disabledWebhooks: (flags.disabledWebhooks || []).filter((webhook) => webhook !== webhookToRemove),
    })
  }

  const handleWebhookKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      addWebhook(e)
    }
  }

  return (
    <div className="space-y-6">
      <div className="space-y-3">
        <div className="space-y-0.5">
          <label className="text-sm font-medium text-gray-700 dark:text-gray-300">Webhook URLs</label>
          <p className="text-xs text-gray-500 dark:text-gray-400">
            GOWA sends WhatsApp events to every active URL. Press Enter or click Add to queue one.
          </p>
        </div>

        {/* Existing Webhooks */}
        {flags.webhooks && flags.webhooks.length > 0 && (
          <div className="space-y-2">
            {flags.webhooks.map((webhook, index) => {
              const disabled = isWebhookDisabled(webhook)
              return (
                <div
                  key={`${webhook}-${index}`}
                  className={`flex gap-2 items-center p-2 rounded-md ${
                    disabled
                      ? 'bg-gray-100 text-gray-500 dark:bg-gray-800/60 dark:text-gray-400'
                      : 'bg-gray-200 dark:bg-gray-700'
                  }`}
                >
                  <span className="rounded bg-gray-300 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-gray-700 dark:bg-gray-600 dark:text-gray-200">
                    {index + 1}
                  </span>
                  <span className={`flex-1 font-mono text-sm truncate ${disabled ? 'text-gray-500 line-through dark:text-gray-400' : 'text-gray-900 dark:text-white'}`}>
                    {webhook}
                  </span>
                  <span className={`text-xs font-medium ${disabled ? 'text-gray-500 dark:text-gray-400' : 'text-green-600 dark:text-green-400'}`}>
                    {disabled ? 'Disabled' : 'Active'}
                  </span>
                  <Switch
                    checked={!disabled}
                    onCheckedChange={(checked) => toggleWebhook(webhook, checked)}
                    aria-label={`${disabled ? 'Enable' : 'Disable'} webhook ${webhook}`}
                  />
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={(e) => removeWebhook(index, e)}
                    className="p-0 w-6 h-6"
                  >
                    <X className="w-3 h-3" />
                  </Button>
                </div>
              )
            })}
          </div>
        )}

        {/* Add New Webhook */}
        <div className="flex gap-2">
          <Input
            placeholder="https://myapp.example.com/webhooks/gowa"
            value={newWebhook}
            onChange={(e) => setNewWebhook(e.target.value)}
            onKeyDown={handleWebhookKeyDown}
            onBlur={handleWebhookBlur}
            className="flex-1"
          />
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={addWebhook}
            disabled={!newWebhook.trim()}
          >
            <Plus className="mr-2 w-4 h-4" />
            Add
          </Button>
        </div>
        <p className="text-xs text-gray-500 dark:text-gray-400">
          Tip: use a public HTTPS URL or a tunnel such as ngrok/localtunnel for local development.
        </p>
      </div>

      <WebhookSecretInput value={flags.webhookSecret} onChange={(secret) => updateFlag('webhookSecret', secret)} />

      <WebhookEventsPicker
        value={flags.webhookEvents}
        onChange={(events) => updateFlag('webhookEvents', events)}
        hasActiveWebhook={(flags.webhooks || []).some((webhook) => !isWebhookDisabled(webhook))}
      />

      <WebhookIgnoreJidsInput
        value={flags.webhookIgnoreJids}
        onChange={(jids) => updateFlag('webhookIgnoreJids', jids)}
      />

      <div className="space-y-2">
        <div className="flex items-start justify-between gap-4">
          <div className="space-y-0.5">
            <label htmlFor="webhook-include-outgoing" className="text-sm font-medium text-gray-700 dark:text-gray-300">
              Include messages sent through the API
            </label>
            <p className="text-xs text-gray-500 dark:text-gray-400">
              Messages your app sends with GOWA's send endpoints also arrive as <code className="font-mono">message</code> events,
              marked <code className="font-mono">is_from_me: true</code> and <code className="font-mono">source: "api"</code>.
              Messages sent from the phone always arrive.
            </p>
          </div>
          <Switch
            id="webhook-include-outgoing"
            checked={flags.webhookIncludeOutgoing ?? false}
            onCheckedChange={(checked) => updateFlag('webhookIncludeOutgoing', checked || undefined)}
          />
        </div>
        {flags.webhookIncludeOutgoing && (
          <p className="flex gap-1.5 text-xs text-amber-700 dark:text-amber-400">
            <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
            A bot that replies to every message must skip events with is_from_me: true, or it will reply to its own messages.
          </p>
        )}
      </div>
    </div>
  )
}

function WebhookSecretInput({ value, onChange }: { value: string | undefined; onChange: (secret: string | undefined) => void }) {
  const [visible, setVisible] = useState(false)
  return (
    <div className="space-y-2">
      <div className="space-y-0.5">
        <label htmlFor="webhook-secret" className="text-sm font-medium text-gray-700 dark:text-gray-300">Secret</label>
        <p className="text-xs text-gray-500 dark:text-gray-400">Signs every webhook request so your app can check it came from this instance.</p>
      </div>
      <div className="flex gap-2">
        <Input
          id="webhook-secret"
          type={visible ? 'text' : 'password'}
          placeholder="No secret"
          value={value ?? ''}
          onChange={(e) => onChange(e.target.value || undefined)}
          autoComplete="off"
          className="flex-1 font-mono text-sm"
        />
        <Button type="button" variant="outline" size="sm" onClick={() => setVisible(!visible)} aria-label={visible ? 'Hide secret' : 'Show secret'}>
          {visible ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
        </Button>
        <Button type="button" variant="outline" size="sm" onClick={() => { onChange(generateSecret()); setVisible(true) }}>
          <RefreshCw className="mr-2 h-4 w-4" />
          Generate
        </Button>
      </div>
    </div>
  )
}
