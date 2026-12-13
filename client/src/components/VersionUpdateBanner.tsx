import { Info } from 'lucide-react'
import { useVersionCheck } from '../hooks/useVersionCheck'

export function VersionUpdateBanner() {
  const { isUpdateAvailable, reload } = useVersionCheck()

  if (!isUpdateAvailable) return null

  return (
    <div
      role="status"
      aria-live="polite"
      className="fixed left-1/2 top-3 z-[60] w-max max-w-[calc(100vw-1.5rem)] -translate-x-1/2 rounded-lg bg-white shadow-md dark:bg-gray-950"
    >
      <div className="flex items-center gap-2.5 rounded-lg border border-indigo-200 bg-indigo-50/90 px-3 py-2 text-sm text-gray-900 dark:border-indigo-800/80 dark:bg-indigo-950/70 dark:text-gray-100">
        <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-indigo-600 text-white">
          <Info className="h-4 w-4" />
        </span>
        <span className="flex flex-col leading-tight">
          <span className="font-semibold">New version available</span>
          <span className="text-xs text-indigo-800 dark:text-indigo-200">
            Reload to get the latest updates.
          </span>
        </span>
        <button
          type="button"
          onClick={reload}
          className="shrink-0 rounded-md bg-gray-900 px-3 py-1 text-xs font-medium text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-gray-900 dark:hover:bg-gray-200"
        >
          Reload
        </button>
      </div>
    </div>
  )
}
