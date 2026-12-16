import { useEffect, useMemo, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useBlocker, type Location } from 'react-router-dom'
import { Loader2, Save, AlertCircle, RotateCcw } from 'lucide-react'
import { apiClient } from '../../lib/api'
import { cn } from '../../lib/utils'
import { changedFlagKeys, changesBySection, FLAG_SECTIONS, type SettingsSectionId } from '../../lib/settingsSections'
import { Button } from '../ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/dialog'
import { CliFlagsSection } from '../CliFlags/index'
import { toast } from '../ui/use-toast'
import { CommandPreview } from './CommandPreview'
import { DangerZoneSection } from './DangerZoneSection'
import type { Instance, CliFlags, InstanceConfig } from '../../types'

interface SettingsSectionProps {
  instance: Instance
  onDeleted: () => void
}

const DEFAULT_FLAGS: CliFlags = { accountValidation: true, os: 'GowaManager' }

function flagsOf(config: string): CliFlags {
  try {
    const parsed: InstanceConfig = JSON.parse(config)
    return parsed.flags ?? DEFAULT_FLAGS
  } catch {
    return DEFAULT_FLAGS
  }
}

// Leaving Settings means opening another instance or another tab; other
// changes to the address (such as the list view) keep the page.
function leavesSettings(current: Location, next: Location) {
  const tab = (location: Location) => new URLSearchParams(location.search).get('tab')
  return current.pathname !== next.pathname || tab(current) !== tab(next)
}

// SettingsSection edits the instance's GOWA command-line configuration, one
// section at a time, and holds the user on the page while changes are
// unsaved. The name is edited in the panel header and the version in the
// version dialog, which opens from the version badge.
export function SettingsSection({ instance, onDeleted }: SettingsSectionProps) {
  const saved = useMemo(() => flagsOf(instance.config), [instance.config])
  const [flags, setFlags] = useState<CliFlags>(saved)
  const [section, setSection] = useState<SettingsSectionId>('access')
  const [restartRequired, setRestartRequired] = useState(false)
  const deleting = useRef(false)
  const queryClient = useQueryClient()

  useEffect(() => {
    setFlags(saved)
  }, [saved])

  const changed = changedFlagKeys(saved, flags)
  const changesPerSection = changesBySection(changed)
  const dirty = changed.length > 0
  const running = instance.status === 'running'
  const draftConfig = JSON.stringify({ args: ['rest', '--port=PORT'], flags } satisfies InstanceConfig)

  const updateMutation = useMutation({
    mutationFn: (config: string) => apiClient.updateInstance(instance.id, { config }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['instances'] })
      queryClient.invalidateQueries({ queryKey: ['instance-statuses'] })
      if (running) setRestartRequired(true)
      toast({ title: 'Settings saved', description: running ? 'Restart the instance to apply them.' : 'They apply the next time the instance starts.', variant: 'success' })
    },
    onError: (error) => {
      console.error('Failed to update instance:', error)
      toast({ title: 'Failed to save settings', description: error.message, variant: 'error' })
    },
  })

  const restartMutation = useMutation({
    mutationFn: () => apiClient.restartInstance(instance.id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['instances'] })
      queryClient.invalidateQueries({ queryKey: ['instance-statuses'] })
      setRestartRequired(false)
      toast({ title: 'Instance restarted', description: 'The instance has been restarted with the latest settings.', variant: 'success' })
    },
    onError: (error) => {
      console.error('Failed to restart instance:', error)
      toast({ title: 'Failed to restart instance', description: error.message, variant: 'error' })
    },
  })

  const save = () => updateMutation.mutateAsync(draftConfig)
  const discard = () => setFlags(saved)

  // In-app navigation waits for a choice; closing or reloading the browser
  // tab gets the browser's own prompt.
  const blocker = useBlocker(({ currentLocation, nextLocation }) => dirty && !deleting.current && leavesSettings(currentLocation, nextLocation))
  useEffect(() => {
    if (!dirty) return
    const onBeforeUnload = (event: BeforeUnloadEvent) => event.preventDefault()
    window.addEventListener('beforeunload', onBeforeUnload)
    return () => window.removeEventListener('beforeunload', onBeforeUnload)
  }, [dirty])

  const saveAndLeave = async () => {
    try {
      await save()
      blocker.proceed?.()
    } catch {
      // The failure toast is shown; stay on the page with the changes.
      blocker.reset?.()
    }
  }

  const current = FLAG_SECTIONS.find((item) => item.id === section)

  return (
    <div className="flex flex-col gap-6 lg:flex-row lg:items-start">
      <nav aria-label="Settings sections" className="lg:sticky lg:top-0 lg:w-48 lg:shrink-0">
        <p className="mb-2 hidden px-3 text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400 lg:block">Settings</p>
        <div className="flex gap-1 overflow-x-auto lg:flex-col">
          {FLAG_SECTIONS.map((item) => (
            <SectionNavItem
              key={item.id}
              label={item.title}
              active={section === item.id}
              changes={changesPerSection[item.id]}
              onClick={() => setSection(item.id)}
            />
          ))}
          <div className="mx-3 my-2 hidden h-px bg-gray-200 dark:bg-gray-800 lg:block" />
          <SectionNavItem label="Danger zone" danger active={section === 'danger'} changes={0} onClick={() => setSection('danger')} />
        </div>
      </nav>

      <div className="min-w-0 flex-1 space-y-6">
        {restartRequired && (
          <div className="flex flex-col gap-3 rounded-lg border border-blue-300 bg-blue-50 p-4 dark:border-blue-800 dark:bg-blue-950/40 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex items-start gap-3">
              <AlertCircle className="mt-0.5 h-5 w-5 text-blue-600 dark:text-blue-400" />
              <div>
                <p className="text-sm font-medium text-blue-900 dark:text-blue-100">Changes saved. Restart instance to apply.</p>
                <p className="text-xs text-blue-700 dark:text-blue-300">The new configuration is used after the process restarts.</p>
              </div>
            </div>
            <Button type="button" size="sm" onClick={() => restartMutation.mutate()} disabled={restartMutation.isPending || updateMutation.isPending} className="sm:shrink-0">
              {restartMutation.isPending ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <RotateCcw className="mr-2 h-4 w-4" />}
              Restart now
            </Button>
          </div>
        )}

        {current ? (
          <>
            <div>
              <h2 className="text-xl font-semibold text-gray-900 dark:text-white">{current.title}</h2>
              <p className="text-sm text-gray-500 dark:text-gray-400">{current.description} Changes apply after a restart.</p>
            </div>
            <div className="rounded-lg border border-gray-200 bg-white p-5 dark:border-gray-800 dark:bg-gray-900">
              <CliFlagsSection section={current.id} flags={flags} onChange={setFlags} gowaVersion={instance.gowa_version || 'latest'} />
            </div>
            <CommandPreview instanceId={instance.id} savedConfig={instance.config} draftConfig={draftConfig} />
          </>
        ) : (
          <DangerZoneSection
            instance={instance}
            onDeleted={() => {
              // The instance is gone, so its unsaved settings are too.
              deleting.current = true
              onDeleted()
            }}
          />
        )}

        {dirty && (
          <div className="sticky bottom-0 z-10 flex flex-col gap-3 rounded-lg bg-gray-900 px-4 py-3 text-gray-50 shadow-lg dark:bg-gray-800 sm:flex-row sm:items-center sm:justify-between">
            <p className="text-sm">
              <span className="font-semibold">{changed.length} unsaved change{changed.length === 1 ? '' : 's'}</span>
              <span className="text-gray-300"> · {running ? 'applied after a restart' : 'applied on next start'}</span>
            </p>
            <div className="flex gap-2">
              <Button type="button" variant="outline" size="sm" onClick={discard} disabled={updateMutation.isPending} className="border-gray-600 text-gray-100 hover:bg-gray-700 hover:text-white dark:border-gray-600">
                Discard
              </Button>
              <Button type="button" size="sm" onClick={() => void save().catch(() => undefined)} disabled={updateMutation.isPending}>
                {updateMutation.isPending ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Save className="mr-2 h-4 w-4" />}
                Save changes
              </Button>
            </div>
          </div>
        )}
      </div>

      <Dialog open={blocker.state === 'blocked'} onOpenChange={(open) => !open && blocker.reset?.()}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Leave without saving?</DialogTitle>
            <DialogDescription>
              You have {changed.length} unsaved change{changed.length === 1 ? '' : 's'} in this instance's settings. They are lost if you leave now.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2 sm:gap-0">
            <Button variant="outline" onClick={() => blocker.reset?.()}>Keep editing</Button>
            <Button
              variant="outline"
              className="border-red-300 text-red-700 hover:bg-red-50 dark:border-red-800 dark:text-red-300 dark:hover:bg-red-950/40"
              onClick={() => {
                discard()
                blocker.proceed?.()
              }}
            >
              Discard changes
            </Button>
            <Button onClick={() => void saveAndLeave()} disabled={updateMutation.isPending}>
              {updateMutation.isPending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              Save and continue
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}

interface SectionNavItemProps {
  label: string
  active: boolean
  changes: number
  danger?: boolean
  onClick: () => void
}

function SectionNavItem({ label, active, changes, danger, onClick }: SectionNavItemProps) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={active ? 'page' : undefined}
      className={cn(
        'flex shrink-0 items-center justify-between gap-3 whitespace-nowrap rounded-md px-3 py-2 text-left text-sm transition-colors',
        active
          ? danger
            ? 'bg-red-50 font-semibold text-red-700 dark:bg-red-950/40 dark:text-red-300'
            : 'bg-indigo-50 font-semibold text-indigo-700 dark:bg-indigo-950/50 dark:text-indigo-300'
          : danger
            ? 'text-red-700 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-950/30'
            : 'text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800',
      )}
    >
      {label}
      {changes > 0 && (
        <span className="h-2 w-2 rounded-full bg-amber-500" title={`${changes} unsaved change${changes === 1 ? '' : 's'}`}>
          <span className="sr-only">, {changes} unsaved change{changes === 1 ? '' : 's'}</span>
        </span>
      )}
    </button>
  )
}
