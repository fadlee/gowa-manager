import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity, Wrench } from 'lucide-react'
import { apiClient } from '../lib/api'
import { Button } from '../components/ui/button'
import { Input } from '../components/ui/input'
import { Switch } from '../components/ui/switch'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card'
import { toast } from '../components/ui/use-toast'
import type { AnalyticsSettings, MaintenanceSettings } from '../types'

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

export function SettingsPage() {
  return (
    <div className="px-4 py-8 mx-auto space-y-6 max-w-4xl sm:px-6 lg:px-8">
      <h2 className="text-2xl font-semibold text-gray-900 dark:text-white">Settings</h2>
      <MaintenanceSettingsCard />
      <AnalyticsSettingsCard />
    </div>
  )
}
