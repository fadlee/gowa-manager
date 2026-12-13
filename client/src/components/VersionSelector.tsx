import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { apiClient } from '../lib/api'
import { AVAILABLE_VERSIONS_FETCH_LIMIT } from '../lib/instanceHealth'
import { groupVersionsByMajor } from '../lib/version'
import { Button } from './ui/button'
import { Badge } from './ui/badge'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectSeparator,
  SelectTrigger,
  SelectValue,
} from './ui/select'
import { Download, AlertCircle, CheckCircle2, Info } from 'lucide-react'

interface VersionSelectorProps {
  value: string
  onChange: (version: string) => void
  disabled?: boolean
}

export function VersionSelector({ value, onChange, disabled }: VersionSelectorProps) {
  const [isInstalling, setIsInstalling] = useState(false)
  const queryClient = useQueryClient()

  // Get installed versions
  const { data: installedVersions = [], refetch: refetchInstalled } = useQuery({
    queryKey: ['versions', 'installed'],
    queryFn: () => apiClient.getInstalledVersions(),
  })

  // Get available versions (large enough window to retain v8, v9, v10+ lines)
  const { data: availableVersions = [], refetch: refetchAvailable } = useQuery({
    queryKey: ['versions', 'available'],
    queryFn: () => apiClient.getAvailableVersions(AVAILABLE_VERSIONS_FETCH_LIMIT),
  })

  // Keep 'latest' pinned at the top, even when GitHub is unreachable.
  const latestOption = availableVersions.find(v => v.version === 'latest') || {
    version: 'latest',
    path: '',
    installed: installedVersions.some(v => v.installed),
    isLatest: false,
  }

  // Group concrete versions by major line (v10, v9, v8, ...) so newer major
  // releases never push older major lines out of the selector.
  const versionGroups = groupVersionsByMajor(availableVersions, installedVersions, {
    perMajorLimit: 5,
    maxMajors: 3,
    selectedVersion: value,
  })

  const allVersions = [latestOption, ...versionGroups.flatMap(group => group.versions)]

  const selectedVersion = allVersions.find(v => v.version === value) ||
    { version: value, installed: false, isLatest: false }

  const handleInstallVersion = async (version: string) => {
    setIsInstalling(true)
    try {
      await apiClient.installVersion(version)
      
      // Invalidate and refetch all version-related queries
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['versions', 'installed'] }),
        queryClient.invalidateQueries({ queryKey: ['versions', 'available'] }),
        refetchInstalled(),
        refetchAvailable()
      ])
      
      // Keep the currently selected version (it should now show as installed)
      // Don't need to change selection since user already selected this version
    } catch (error) {
      console.error('Failed to install version:', error)
    } finally {
      setIsInstalling(false)
    }
  }

  return (
    <div className="space-y-2">
      <div className="flex gap-2 items-center">
        <Select value={value} onValueChange={onChange} disabled={disabled}>
          <SelectTrigger className="flex-1">
            <SelectValue placeholder="Select version" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={latestOption.version}>
              <span className="flex items-center gap-2">
                {latestOption.version}
                {latestOption.isLatest && <Badge variant="secondary" className="text-xs py-0">Latest</Badge>}
                {!latestOption.installed && <span className="text-yellow-500 text-xs">(Not Installed)</span>}
              </span>
            </SelectItem>
            {versionGroups.map((group) => (
              <SelectGroup key={group.major}>
                <SelectSeparator />
                <SelectLabel className="text-xs text-gray-500 dark:text-gray-400">
                  GOWA {group.label}
                </SelectLabel>
                {group.versions.map((version) => (
                  <SelectItem key={version.version} value={version.version}>
                    <span className="flex items-center gap-2">
                      {version.version}
                      {version.isLatest && <Badge variant="secondary" className="text-xs py-0">Latest</Badge>}
                      {!version.installed && <span className="text-yellow-500 text-xs">(Not Installed)</span>}
                    </span>
                  </SelectItem>
                ))}
              </SelectGroup>
            ))}
          </SelectContent>
        </Select>

        {!selectedVersion?.installed && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => handleInstallVersion(value)}
            disabled={isInstalling || disabled}
            className="flex items-center gap-1"
          >
            <Download className="h-4 w-4" />
            {isInstalling ? 'Installing...' : 'Install'}
          </Button>
        )}
      </div>

      {/* Status indicators */}
      <div className="flex items-center gap-2 text-sm">
        {selectedVersion?.installed ? (
          <div className="flex items-center gap-1 text-green-600 dark:text-green-400">
            <CheckCircle2 className="h-4 w-4" />
            <span>Installed</span>
          </div>
        ) : (
          <div className="flex items-center gap-1 text-yellow-600 dark:text-yellow-400">
            <AlertCircle className="h-4 w-4" />
            <span>Not installed</span>
          </div>
        )}
      </div>

      {!selectedVersion?.installed && (
        <p className="text-xs text-yellow-600 dark:text-yellow-400 flex items-center gap-1">
          <AlertCircle className="h-3 w-3" />
          Install this version before using it
        </p>
      )}

      {value === 'latest' && (
        <p className="text-xs text-blue-600 dark:text-blue-400 flex items-center gap-1">
          <Info className="h-3 w-3" />
          "latest" will auto-update and restart when a new version is available
        </p>
      )}
    </div>
  )
}
