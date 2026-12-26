import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity, Bell, Wrench } from 'lucide-react'
import { apiClient } from '../lib/api'
import { Button } from '../components/ui/button'
import { Input } from '../components/ui/input'
import { Switch } from '../components/ui/switch'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card'
import { toast } from '../components/ui/use-toast'
import type { AnalyticsSettings, MaintenanceSettings, NotificationChannel, NotificationEvents, NotificationSettings, NotificationSettingsUpdate } from '../types'

const ANALYTICS_SETTINGS_KEY = ['analytics-settings']

// Mirrors the bounds enforced by the server (internal/analytics/settings.go).
const FIELDS: Array<{ key: Exclude<keyof AnalyticsSettings, 'enabled'>; label: string; unit: string; min: number; max: number; help: string }> = [
  { key: 'sampleIntervalSeconds', label: 'Sample every', unit: 'seconds', min: 10, max: 300, help: 'How often CPU, memory and disk usage of each running instance is recorded.' },
  { key: 'rawRetentionHours', label: 'Keep raw samples for', unit: 'hours', min: 1, max: 168, help: 'Detailed data for short ranges. Older samples are removed after they are summarized per hour.' },
  { key: 'rollupRetentionDays', label: 'Keep hourly summaries for', unit: 'days', min: 1, max: 365, help: 'Hourly averages and peaks used for long ranges such as 7 or 30 days.' },
]

function SettingsNotLoaded({ error, onRetry }: { error: Error | null; onRetry: () => void }) {
  if (!error) return <div className="h-48 animate-pulse rounded-md bg-gray-100 dark:bg-gray-800" aria-busy="true" />
  return (
    <div role="alert" className="space-y-3">
      <p className="text-sm text-red-600 dark:text-red-400">Failed to load settings: {error.message}</p>
      <Button type="button" variant="outline" onClick={onRetry}>Try again</Button>
    </div>
  )
}

function AnalyticsSettingsCard() {
  const queryClient = useQueryClient()
  const { data, error, refetch } = useQuery({
    queryKey: ANALYTICS_SETTINGS_KEY,
    queryFn: () => apiClient.getAnalyticsSettings(),
  })
  const [form, setForm] = useState<AnalyticsSettings | null>(null)
  useEffect(() => {
    if (data) setForm(data)
  }, [data])

  const mutation = useMutation({
    mutationFn: (settings: AnalyticsSettings) => apiClient.updateAnalyticsSettings(settings),
    onSuccess: saved => {
      queryClient.setQueryData(ANALYTICS_SETTINGS_KEY, saved)
      toast({ title: 'Settings saved', description: 'Resource analytics uses the new settings now.', variant: 'success' })
    },
    onError: (error: Error) => toast({ title: 'Failed to save settings', description: error.message, variant: 'error' }),
  })

  const invalid = form ? FIELDS.find(f => !Number.isInteger(form[f.key]) || form[f.key] < f.min || form[f.key] > f.max) : undefined
  const dirty = !!form && !!data && JSON.stringify(form) !== JSON.stringify(data)

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-lg"><Activity className="h-5 w-5" />Resource analytics</CardTitle>
        <CardDescription>Records resource usage of running instances for the charts in each instance's Analytics tab.</CardDescription>
      </CardHeader>
      <CardContent>
        {!form ? (
          <SettingsNotLoaded error={error} onRetry={() => void refetch()} />
        ) : (
          <form
            onSubmit={event => {
              event.preventDefault()
              if (!invalid) mutation.mutate(form)
            }}
          >
            {/* Locked while saving: the saved values replace the form. */}
            <fieldset disabled={mutation.isPending} className="min-w-0 space-y-5">
              <label className="flex items-center justify-between gap-4">
                <span>
                  <span className="block text-sm font-medium text-gray-900 dark:text-white">Record resource usage</span>
                  <span className="block text-sm text-gray-500 dark:text-gray-400">When off, no new samples are taken. Existing data stays until its retention ends.</span>
                </span>
                <Switch checked={form.enabled} onCheckedChange={enabled => setForm({ ...form, enabled })} aria-label="Record resource usage" />
              </label>
              {FIELDS.map(field => {
                const value = form[field.key]
                const outOfRange = !Number.isInteger(value) || value < field.min || value > field.max
                return (
                  <div key={field.key} className="space-y-1">
                    <label htmlFor={field.key} className="block text-sm font-medium text-gray-700 dark:text-gray-300">{field.label}</label>
                    <div className="flex items-center gap-2">
                      <Input
                        id={field.key}
                        type="number"
                        inputMode="numeric"
                        min={field.min}
                        max={field.max}
                        step={1}
                        value={Number.isNaN(value) ? '' : value}
                        onChange={event => setForm({ ...form, [field.key]: event.target.valueAsNumber })}
                        aria-invalid={outOfRange}
                        aria-describedby={`${field.key}-help`}
                        className="w-32"
                      />
                      <span className="text-sm text-gray-600 dark:text-gray-400">{field.unit}</span>
                    </div>
                    <p id={`${field.key}-help`} className={outOfRange ? 'text-sm text-red-600 dark:text-red-400' : 'text-sm text-gray-500 dark:text-gray-400'}>
                      {outOfRange ? `Enter a whole number from ${field.min} to ${field.max}.` : field.help}
                    </p>
                  </div>
                )
              })}
              <div className="flex gap-2">
                <Button type="submit" disabled={!dirty || !!invalid || mutation.isPending}>{mutation.isPending ? 'Saving…' : 'Save'}</Button>
                {dirty && <Button type="button" variant="outline" onClick={() => data && setForm(data)}>Reset</Button>}
              </div>
            </fieldset>
          </form>
        )}
      </CardContent>
    </Card>
  )
}

const MAINTENANCE_SETTINGS_KEY = ['maintenance-settings']
// Mirrors the bound enforced by the server (internal/maintenance/settings.go).
const MAX_MEDIA_RETENTION_DAYS = 365

function MaintenanceSettingsCard() {
  const queryClient = useQueryClient()
  const { data, error, refetch } = useQuery({
    queryKey: MAINTENANCE_SETTINGS_KEY,
    queryFn: () => apiClient.getMaintenanceSettings(),
  })
  const [form, setForm] = useState<MaintenanceSettings | null>(null)
  useEffect(() => {
    if (data) setForm(data)
  }, [data])

  const mutation = useMutation({
    mutationFn: (settings: MaintenanceSettings) => apiClient.updateMaintenanceSettings(settings),
    onSuccess: saved => {
      queryClient.setQueryData(MAINTENANCE_SETTINGS_KEY, saved)
      toast({ title: 'Settings saved', description: 'Maintenance uses the new settings now.', variant: 'success' })
    },
    onError: (error: Error) => toast({ title: 'Failed to save settings', description: error.message, variant: 'error' }),
  })

  const days = form?.mediaRetentionDays ?? 0
  const invalid = !Number.isInteger(days) || days < 0 || days > MAX_MEDIA_RETENTION_DAYS
  const dirty = !!form && !!data && JSON.stringify(form) !== JSON.stringify(data)

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-lg"><Wrench className="h-5 w-5" />Maintenance</CardTitle>
        <CardDescription>What the manager does on its own in the background.</CardDescription>
      </CardHeader>
      <CardContent>
        {!form ? (
          <SettingsNotLoaded error={error} onRetry={() => void refetch()} />
        ) : (
          <form
            onSubmit={event => {
              event.preventDefault()
              if (!invalid) mutation.mutate(form)
            }}
          >
            {/* Locked while saving: the saved values replace the form. */}
            <fieldset disabled={mutation.isPending} className="min-w-0 space-y-5">
              <label className="flex items-center justify-between gap-4">
                <span>
                  <span className="block text-sm font-medium text-gray-900 dark:text-white">Update GOWA automatically</span>
                  <span className="block text-sm text-gray-500 dark:text-gray-400">Installs new GOWA releases and restarts running instances that use the latest version. When off, you install versions yourself.</span>
                </span>
                <Switch checked={form.autoUpdateEnabled} onCheckedChange={autoUpdateEnabled => setForm({ ...form, autoUpdateEnabled })} aria-label="Update GOWA automatically" />
              </label>
              <label className="flex items-center justify-between gap-4">
                <span>
                  <span className="block text-sm font-medium text-gray-900 dark:text-white">Delete old media every day</span>
                  <span className="block text-sm text-gray-500 dark:text-gray-400">Runs at midnight UTC and removes media files that instances downloaded.</span>
                </span>
                <Switch checked={form.mediaCleanupEnabled} onCheckedChange={mediaCleanupEnabled => setForm({ ...form, mediaCleanupEnabled })} aria-label="Delete old media every day" />
              </label>
              <div className="space-y-1">
                <label htmlFor="mediaRetentionDays" className="block text-sm font-medium text-gray-700 dark:text-gray-300">Keep media for</label>
                <div className="flex items-center gap-2">
                  <Input
                    id="mediaRetentionDays"
                    type="number"
                    inputMode="numeric"
                    min={0}
                    max={MAX_MEDIA_RETENTION_DAYS}
                    step={1}
                    disabled={!form.mediaCleanupEnabled}
                    value={Number.isNaN(days) ? '' : days}
                    onChange={event => setForm({ ...form, mediaRetentionDays: event.target.valueAsNumber })}
                    aria-invalid={invalid}
                    aria-describedby="mediaRetentionDays-help"
                    className="w-32"
                  />
                  <span className="text-sm text-gray-600 dark:text-gray-400">days</span>
                </div>
                <p id="mediaRetentionDays-help" className={invalid ? 'text-sm text-red-600 dark:text-red-400' : 'text-sm text-gray-500 dark:text-gray-400'}>
                  {invalid ? `Enter a whole number from 0 to ${MAX_MEDIA_RETENTION_DAYS}.` : 'With 0, all media is deleted at every cleanup.'}
                </p>
              </div>
              <div className="flex gap-2">
                <Button type="submit" disabled={!dirty || invalid || mutation.isPending}>{mutation.isPending ? 'Saving…' : 'Save'}</Button>
                {dirty && <Button type="button" variant="outline" onClick={() => data && setForm(data)}>Reset</Button>}
              </div>
            </fieldset>
          </form>
        )}
      </CardContent>
    </Card>
  )
}

const NOTIFICATION_SETTINGS_KEY = ['notification-settings']
const CHANNEL_NAMES: Record<NotificationChannel, string> = { telegram: 'Telegram', webhook: 'Webhook' }

const EVENT_FIELDS: Array<{ key: keyof NotificationEvents; label: string; help: string }> = [
  { key: 'crash', label: 'Instance crashed', help: 'At most once an hour per instance. The manager restarts it on its own.' },
  { key: 'down', label: 'Instance stays down', help: 'The automatic restarts did not help, or it could not be started with the manager.' },
  { key: 'logout', label: 'WhatsApp logged out', help: 'A linked device was logged out or disconnected for about 3 minutes, also when you did it yourself.' },
  { key: 'recovery', label: 'Problem solved', help: 'The instance runs again for 10 minutes, or the device is connected again.' },
]

// Shows the saved secret only as a hint. value is undefined while it is
// unchanged, and '' when it will be removed.
function SecretInput({ id, label, hint, placeholder, help, value, onChange }: { id: string; label: string; hint: string; placeholder: string; help: string; value?: string; onChange: (value?: string) => void }) {
  const removed = value === '' && !!hint
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-sm font-medium text-gray-700 dark:text-gray-300">{label}</label>
      <Input id={id} type="password" autoComplete="off" value={value ?? ''} placeholder={hint && !removed ? `Saved (${hint})` : placeholder} onChange={event => onChange(event.target.value || undefined)} aria-describedby={`${id}-help`} />
      <p id={`${id}-help`} className="text-sm text-gray-500 dark:text-gray-400">
        {removed ? 'Will be removed when you save. ' : hint ? 'Leave empty to keep the saved one. ' : `${help} `}
        {hint && (
          <button type="button" className="font-medium underline" onClick={() => onChange(removed ? undefined : '')}>{removed ? 'Keep it' : 'Remove it'}</button>
        )}
      </p>
    </div>
  )
}

function toNotificationForm({ telegram, webhook, events }: NotificationSettings): NotificationSettingsUpdate {
  return { telegram: { enabled: telegram.enabled, chatId: telegram.chatId }, webhook: { enabled: webhook.enabled }, events }
}

function NotificationSettingsCard() {
  const queryClient = useQueryClient()
  const { data, error, refetch } = useQuery({
    queryKey: NOTIFICATION_SETTINGS_KEY,
    queryFn: () => apiClient.getNotificationSettings(),
  })
  // Null while nothing is edited, so that refetched settings show up in the
  // form without undoing edits.
  const [edited, setEdited] = useState<NotificationSettingsUpdate | null>(null)
  const saved = data ? toNotificationForm(data) : null
  const form = edited ?? saved
  const isSaved = (settings: NotificationSettingsUpdate | null) => JSON.stringify(settings) === JSON.stringify(saved)
  const setForm = (settings: NotificationSettingsUpdate) => setEdited(isSaved(settings) ? null : settings)

  const save = useMutation({
    mutationFn: (settings: NotificationSettingsUpdate) => apiClient.updateNotificationSettings(settings),
    onSuccess: saved => {
      queryClient.setQueryData(NOTIFICATION_SETTINGS_KEY, saved)
      setEdited(null)
      toast({ title: 'Settings saved', description: 'Notifications use the new settings now.', variant: 'success' })
    },
    onError: (error: Error) => toast({ title: 'Failed to save settings', description: error.message, variant: 'error' }),
  })
  const test = useMutation({
    mutationFn: () => apiClient.sendTestNotification(),
    onSuccess: results => {
      const failed = Object.values(results).some(result => !result.ok)
      toast(failed
        ? { title: 'Test message failed', description: 'See the result below.', variant: 'error' }
        : { title: 'Test message sent', description: 'Check that it arrived.', variant: 'success' })
    },
    onError: (error: Error) => toast({ title: 'Failed to send the test message', description: error.message, variant: 'error' }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: NOTIFICATION_SETTINGS_KEY }),
  })

  const busy = save.isPending || test.isPending
  const dirty = !isSaved(form)
  const canTest = !!data && (data.telegram.enabled || data.webhook.enabled) && !dirty

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-lg"><Bell className="h-5 w-5" />Notifications</CardTitle>
        <CardDescription>Tells you when an instance crashes or WhatsApp logs out. Crash messages include a line from the instance's log.</CardDescription>
      </CardHeader>
      <CardContent>
        {!form || !data ? (
          <SettingsNotLoaded error={error} onRetry={() => void refetch()} />
        ) : (
          <form
            aria-label="Notifications"
            onSubmit={event => {
              event.preventDefault()
              save.mutate(form)
            }}
          >
            {/* Locked while saving: the saved values replace the form. */}
            <fieldset disabled={busy} className="min-w-0 space-y-5">
              <label className="flex items-center justify-between gap-4">
                <span>
                  <span className="block text-sm font-medium text-gray-900 dark:text-white">Send to Telegram</span>
                  <span className="block text-sm text-gray-500 dark:text-gray-400">Messages come from your own Telegram bot.</span>
                </span>
                <Switch checked={form.telegram.enabled} onCheckedChange={enabled => setForm({ ...form, telegram: { ...form.telegram, enabled } })} aria-label="Send to Telegram" />
              </label>
              {(form.telegram.enabled || data.telegram.botTokenHint) && (
                <div className="grid gap-4 sm:grid-cols-2">
                  <SecretInput id="telegramBotToken" label="Bot token" hint={data.telegram.botTokenHint} placeholder="123456:ABC-def" help="Create a bot with @BotFather to get one." value={form.telegram.botToken} onChange={botToken => setForm({ ...form, telegram: { ...form.telegram, botToken } })} />
                  <div className="space-y-1">
                    <label htmlFor="telegramChatId" className="block text-sm font-medium text-gray-700 dark:text-gray-300">Chat ID</label>
                    <Input id="telegramChatId" value={form.telegram.chatId} placeholder="123456789" onChange={event => setForm({ ...form, telegram: { ...form.telegram, chatId: event.target.value } })} aria-describedby="telegramChatId-help" />
                    <p id="telegramChatId-help" className="text-sm text-gray-500 dark:text-gray-400">A user, a group, or a @channel. Send the bot a message first, or add it to the group.</p>
                  </div>
                </div>
              )}
              <label className="flex items-center justify-between gap-4">
                <span>
                  <span className="block text-sm font-medium text-gray-900 dark:text-white">Send to a webhook</span>
                  <span className="block text-sm text-gray-500 dark:text-gray-400">Posts JSON to a URL, for example a workflow in n8n.</span>
                </span>
                <Switch checked={form.webhook.enabled} onCheckedChange={enabled => setForm({ ...form, webhook: { ...form.webhook, enabled } })} aria-label="Send to a webhook" />
              </label>
              {(form.webhook.enabled || data.webhook.urlHint) && (
                <SecretInput id="notificationWebhookUrl" label="Webhook URL" hint={data.webhook.urlHint} placeholder="https://example.com/hook" help="Must start with http:// or https://." value={form.webhook.url} onChange={url => setForm({ ...form, webhook: { ...form.webhook, url } })} />
              )}

              <div role="group" aria-label="Notify about" className="space-y-4 border-t border-gray-200 pt-5 dark:border-gray-700">
                {EVENT_FIELDS.map(({ key, label, help }) => (
                  <label key={key} className="flex items-center justify-between gap-4">
                    <span>
                      <span className="block text-sm font-medium text-gray-900 dark:text-white">{label}</span>
                      <span className="block text-sm text-gray-500 dark:text-gray-400">{help}</span>
                    </span>
                    <Switch checked={form.events[key]} onCheckedChange={checked => setForm({ ...form, events: { ...form.events, [key]: checked } })} aria-label={label} />
                  </label>
                ))}
              </div>

              <div className="flex flex-wrap gap-2">
                <Button type="submit" disabled={!dirty || busy}>{save.isPending ? 'Saving…' : 'Save'}</Button>
                {dirty && <Button type="button" variant="outline" onClick={() => setEdited(null)}>Reset</Button>}
                <Button type="button" variant="outline" disabled={!canTest || busy} onClick={() => test.mutate()}>{test.isPending ? 'Sending…' : 'Send test message'}</Button>
              </div>
              {(Object.keys(CHANNEL_NAMES) as NotificationChannel[]).map(channel => {
                const last = data.lastDelivery[channel]
                return last && (
                  <p key={channel} className={last.ok ? 'text-sm text-gray-500 dark:text-gray-400' : 'text-sm text-red-600 dark:text-red-400'}>
                    {CHANNEL_NAMES[channel]}: {last.ok ? 'last message sent' : `last message failed (${last.error})`}, {new Date(last.at).toLocaleString()}
                  </p>
                )
              })}
            </fieldset>
          </form>
        )}
      </CardContent>
    </Card>
  )
}

export function SettingsPage() {
  return (
    <div className="px-4 py-8 mx-auto space-y-6 max-w-4xl sm:px-6 lg:px-8">
      <h2 className="text-2xl font-semibold text-gray-900 dark:text-white">Settings</h2>
      <NotificationSettingsCard />
      <MaintenanceSettingsCard />
      <AnalyticsSettingsCard />
    </div>
  )
}
