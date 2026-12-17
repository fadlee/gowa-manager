import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity } from 'lucide-react'
import { apiClient } from '../lib/api'
import { Button } from '../components/ui/button'
import { Input } from '../components/ui/input'
import { Switch } from '../components/ui/switch'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card'
import { toast } from '../components/ui/use-toast'
import type { AnalyticsSettings } from '../types'

const ANALYTICS_SETTINGS_KEY = ['analytics-settings']

// Mirrors the bounds enforced by the server (internal/analytics/settings.go).
const FIELDS: Array<{ key: Exclude<keyof AnalyticsSettings, 'enabled'>; label: string; unit: string; min: number; max: number; help: string }> = [
  { key: 'sampleIntervalSeconds', label: 'Sample every', unit: 'seconds', min: 10, max: 300, help: 'How often CPU, memory and disk usage of each running instance is recorded.' },
  { key: 'rawRetentionHours', label: 'Keep raw samples for', unit: 'hours', min: 1, max: 168, help: 'Detailed data for short ranges. Older samples are removed after they are summarized per hour.' },
  { key: 'rollupRetentionDays', label: 'Keep hourly summaries for', unit: 'days', min: 1, max: 365, help: 'Hourly averages and peaks used for long ranges such as 7 or 30 days.' },
]

function AnalyticsSettingsCard() {
  const queryClient = useQueryClient()
  const { data, isLoading } = useQuery({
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
        {isLoading || !form ? (
          <div className="h-48 animate-pulse rounded-md bg-gray-100 dark:bg-gray-800" aria-busy="true" />
        ) : (
          <form
            className="space-y-5"
            onSubmit={event => {
              event.preventDefault()
              if (!invalid) mutation.mutate(form)
            }}
          >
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
      <AnalyticsSettingsCard />
    </div>
  )
}
