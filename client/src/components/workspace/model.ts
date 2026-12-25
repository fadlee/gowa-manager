import type { Instance, InstanceStatus } from '../../types'
import { getInstanceHealth, type InstanceHealth } from '../../lib/instanceHealth'
import type { InstanceFilter } from './primitives'

export interface InstanceRowData {
  instance: Instance
  status: InstanceStatus | undefined
  health: InstanceHealth
}

export function buildRows(instances: Instance[], statuses: Map<number, InstanceStatus>, latestVersion?: string, newestInstalled?: string): InstanceRowData[] {
  return instances.map(instance => {
    const status = statuses.get(instance.id)
    return { instance, status, health: getInstanceHealth(instance, status, latestVersion, newestInstalled) }
  })
}

export function matchesFilter(row: InstanceRowData, filter: InstanceFilter): boolean {
  switch (filter) {
    case 'attention': return row.health.needsAttention
    case 'running': return ['running', 'starting', 'stopping'].includes(row.health.state)
    case 'stopped': return row.health.state === 'stopped'
    case 'error': return row.health.state === 'error'
    case 'update': return row.health.outdated
    default: return true
  }
}

export function matchesSearch(row: InstanceRowData, search: string): boolean {
  const query = search.trim().toLowerCase()
  if (!query) return true
  const { instance } = row
  return `${instance.name} ${instance.key} ${instance.port ?? ''} ${instance.gowa_version ?? ''} ${row.health.version ?? ''}`.toLowerCase().includes(query)
}

// sortRows puts instances that need attention first, then sorts by name.
export function sortRows(rows: InstanceRowData[]): InstanceRowData[] {
  return [...rows].sort((a, b) =>
    Number(b.health.needsAttention) - Number(a.health.needsAttention) ||
    a.instance.name.localeCompare(b.instance.name, undefined, { sensitivity: 'base' }),
  )
}

export function countFilters(rows: InstanceRowData[]): Record<InstanceFilter, number> {
  return {
    all: rows.length,
    attention: rows.filter(row => matchesFilter(row, 'attention')).length,
    running: rows.filter(row => matchesFilter(row, 'running')).length,
    stopped: rows.filter(row => matchesFilter(row, 'stopped')).length,
    error: rows.filter(row => matchesFilter(row, 'error')).length,
    update: rows.filter(row => matchesFilter(row, 'update')).length,
  }
}

export function rowSubtitle(row: InstanceRowData): string {
  const { health } = row
  if (health.state === 'error') return health.errorMessage || 'Error'
  if (health.needsLogin) return 'WhatsApp not logged in'
  if (health.state === 'running') {
    const devices = health.devices
    return devices === undefined ? 'Running' : `${devices} device${devices === 1 ? '' : 's'} connected`
  }
  if (health.state === 'starting') return 'Starting…'
  if (health.state === 'stopping') return 'Stopping…'
  return health.state === 'stopped' ? 'Stopped' : 'Unknown status'
}

/** Formats an instance uptime, which the API reports in seconds. */
export function formatUptime(uptimeSeconds: number | null | undefined): string {
  if (!uptimeSeconds) return '—'
  const minutes = Math.floor(uptimeSeconds / 60)
  const hours = Math.floor(minutes / 60)
  const days = Math.floor(hours / 24)
  if (days > 0) return `${days}d ${hours % 24}h`
  if (hours > 0) return `${hours}h ${minutes % 60}m`
  if (minutes > 0) return `${minutes}m`
  return `${Math.floor(uptimeSeconds)}s`
}

export function formatMemory(memoryMB: number | undefined): string {
  if (memoryMB === undefined) return '—'
  return memoryMB >= 1024 ? `${(memoryMB / 1024).toFixed(1)} GB` : `${memoryMB.toFixed(0)} MB`
}

/** The version label for an instance: its version number, or "latest" when the number is not known yet. */
export function versionLabel(health: InstanceHealth): string {
  return health.version || 'latest'
}

/** Tooltip text that explains where the version comes from. */
export function versionTitle(health: InstanceHealth): string {
  const parts = [health.followsLatest ? 'GOWA version (set to latest installed)' : 'GOWA version (fixed)']
  if (health.outdated) parts.push('a newer release is available')
  return parts.join(', ')
}
