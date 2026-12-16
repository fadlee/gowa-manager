import { useEffect, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { ChevronDown, ChevronRight, Loader2, Terminal } from 'lucide-react'
import { apiClient } from '../../lib/api'
import { cn } from '../../lib/utils'

interface CommandPreviewProps {
  instanceId: number
  // The saved config, so a save refreshes the preview of the same draft.
  savedConfig: string
  draftConfig: string
}

// CommandPreview shows the command GOWA starts with, as the server builds it,
// marking what the unsaved changes add or drop. Passwords and secrets come
// back masked.
export function CommandPreview({ instanceId, savedConfig, draftConfig }: CommandPreviewProps) {
  const [open, setOpen] = useState(false)
  // Wait for typing to pause before asking the server again.
  const [config, setConfig] = useState(draftConfig)
  useEffect(() => {
    const timer = setTimeout(() => setConfig(draftConfig), 400)
    return () => clearTimeout(timer)
  }, [draftConfig])

  const preview = useQuery({
    queryKey: ['command-preview', instanceId, savedConfig, config],
    queryFn: () => apiClient.getCommandPreview(instanceId, config),
    enabled: open,
    placeholderData: keepPreviousData,
  })
  const lines = preview.data?.lines ?? []
  const hasChanges = lines.some((line) => line.change)

  return (
    <div className="rounded-lg border border-gray-200 bg-white dark:border-gray-800 dark:bg-gray-900">
      <button
        type="button"
        onClick={() => setOpen(!open)}
        aria-expanded={open}
        className="flex w-full items-center gap-2 px-4 py-3 text-left text-sm font-medium text-gray-800 hover:bg-gray-50 dark:text-gray-100 dark:hover:bg-gray-800/60"
      >
        {open ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />}
        <Terminal className="h-4 w-4 text-gray-500" aria-hidden="true" />
        Command preview
        <span className="ml-auto hidden text-xs font-normal text-gray-500 dark:text-gray-400 sm:inline">How GOWA starts with these settings</span>
      </button>

      {open && (
        <div className="border-t border-gray-200 dark:border-gray-800">
          {preview.isError ? (
            <p className="px-4 py-3 text-sm text-red-600 dark:text-red-400">Could not load the preview: {preview.error.message}</p>
          ) : preview.isPending ? (
            <p className="flex items-center gap-2 px-4 py-3 text-sm text-gray-500"><Loader2 className="h-4 w-4 animate-spin" />Loading…</p>
          ) : (
            <>
              <pre
                className={cn('overflow-x-auto bg-gray-950 px-4 py-3 font-mono text-xs leading-6 text-gray-200', preview.isFetching && 'opacity-70')}
                aria-label="GOWA command"
              >
                {lines.map((line, index) => (
                  <div
                    key={`${index}-${line.arg}`}
                    className={cn(
                      'whitespace-pre-wrap break-all',
                      line.change === 'added' && 'text-amber-300',
                      line.change === 'removed' && 'text-red-400 line-through',
                    )}
                  >
                    <span aria-hidden="true">{line.change === 'added' ? '+ ' : line.change === 'removed' ? '- ' : '  '}</span>
                    {line.change && <span className="sr-only">{line.change === 'added' ? 'Added: ' : 'Removed: '}</span>}
                    {index === 0 ? `gowa ${line.arg}` : `    ${line.arg}`}
                  </div>
                ))}
              </pre>
              <p className="px-4 py-2 text-xs text-gray-500 dark:text-gray-400">
                {hasChanges ? '+ added and - removed by unsaved changes. ' : ''}Passwords and secrets are masked.
              </p>
            </>
          )}
        </div>
      )}
    </div>
  )
}
