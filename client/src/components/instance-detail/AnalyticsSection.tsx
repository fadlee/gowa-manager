import { useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Activity, Cpu, HardDrive, MemoryStick } from 'lucide-react'
import { apiClient } from '../../lib/api'
import { useAuth } from '../../lib/auth'
import { cn } from '../../lib/utils'
import { formatMemory } from '../workspace/model'
import type { Instance, ResourceHistory, ResourcePoint, ResourceRange } from '../../types'

const RANGES: Array<{ value: ResourceRange; label: string }> = [
  { value: '1h', label: '1h' },
  { value: '6h', label: '6h' },
  { value: '24h', label: '24h' },
  { value: '7d', label: '7d' },
  { value: '30d', label: '30d' },
]

const formatPercent = (value: number) => `${value.toFixed(1)}%`

function formatDuration(seconds: number): string {
  if (seconds % 3600 === 0) return `${seconds / 3600} h`
  if (seconds % 60 === 0) return `${seconds / 60} min`
  return `${seconds} s`
}

function formatTime(unix: number, long: boolean): string {
  const date = new Date(unix * 1000)
  return long
    ? date.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
    : date.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
}

/** Rounds up to 1, 2, 2.5, 5 or 10 times a power of ten, so the axis top reads well. */
function niceMax(value: number): number {
  if (value <= 0) return 1
  const power = 10 ** Math.floor(Math.log10(value))
  const scaled = value / power
  const step = scaled <= 1 ? 1 : scaled <= 2 ? 2 : scaled <= 2.5 ? 2.5 : scaled <= 5 ? 5 : 10
  return step * power
}

interface Series {
  label: string
  value: (point: ResourcePoint) => number | undefined
  className: string
  dashed?: boolean
}

interface UsageChartProps {
  title: string
  icon: React.ReactNode
  history: ResourceHistory
  series: Series[]
  format: (value: number) => string
  /** Fixed axis top, such as 100 for percentages; otherwise from the data. */
  ceiling?: number
}

const WIDTH = 600
const HEIGHT = 140

function UsageChart({ title, icon, history, series, format, ceiling }: UsageChartProps) {
  const ref = useRef<HTMLDivElement>(null)
  const [hover, setHover] = useState<number | null>(null)
  const { points, from, to, bucketSeconds } = history
  const long = to - from >= 24 * 3600

  const top = useMemo(() => {
    let max = 0
    for (const point of points) for (const s of series) max = Math.max(max, s.value(point) ?? 0)
    return ceiling !== undefined && max <= ceiling ? ceiling : niceMax(max)
  }, [points, series, ceiling])

  const x = (t: number) => ((t - from) / Math.max(to - from, 1)) * WIDTH
  const y = (v: number) => HEIGHT - (v / top) * HEIGHT

  // A gap wider than two buckets means the instance was stopped or sampling
  // was off: break the line there instead of drawing across it.
  const paths = series.map(s => {
    let d = ''
    let prev: number | null = null
    for (const point of points) {
      const v = s.value(point)
      if (v === undefined) { prev = null; continue }
      const start = prev === null || point.t - prev > bucketSeconds * 2
      d += `${start ? 'M' : 'L'}${x(point.t + bucketSeconds / 2).toFixed(1)},${y(v).toFixed(1)}`
      prev = point.t
    }
    return d
  })

  const onMove = (event: React.MouseEvent<HTMLDivElement>) => {
    const box = ref.current?.getBoundingClientRect()
    if (!box || points.length === 0) return
    const t = from + ((event.clientX - box.left) / box.width) * (to - from)
    let best = 0
    for (let i = 1; i < points.length; i++) {
      if (Math.abs(points[i].t - t) < Math.abs(points[best].t - t)) best = i
    }
    setHover(best)
  }

  const hovered = hover !== null ? points[hover] : undefined
  const hoverLeft = hovered ? (x(hovered.t + bucketSeconds / 2) / WIDTH) * 100 : 0

  return (
    <div className="rounded-lg border border-gray-200 bg-white p-4 dark:border-gray-800 dark:bg-gray-900">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h4 className="flex items-center gap-2 text-sm font-medium text-gray-700 dark:text-gray-200">{icon}{title}</h4>
        <div className="flex gap-3 text-xs text-gray-500 dark:text-gray-400">
          {series.map(s => (
            <span key={s.label} className="flex items-center gap-1.5">
              <svg width="14" height="4" aria-hidden="true"><line x1="0" y1="2" x2="14" y2="2" className={s.className} strokeWidth="2" strokeDasharray={s.dashed ? '3 2' : undefined} /></svg>
              {s.label}
            </span>
          ))}
        </div>
      </div>
      <div className="flex gap-2">
        <div className="flex w-14 shrink-0 flex-col justify-between text-right text-[11px] tabular-nums text-gray-500 dark:text-gray-400" aria-hidden="true">
          <span>{format(top)}</span>
          <span>{format(0)}</span>
        </div>
        <div ref={ref} className="relative min-w-0 flex-1" onMouseMove={onMove} onMouseLeave={() => setHover(null)}>
          <svg viewBox={`0 0 ${WIDTH} ${HEIGHT}`} preserveAspectRatio="none" className="h-36 w-full overflow-visible" role="img" aria-label={`${title} over the last ${history.range}`}>
            {[0, 0.5, 1].map(f => (
              <line key={f} x1="0" x2={WIDTH} y1={HEIGHT * f} y2={HEIGHT * f} className="stroke-gray-200 dark:stroke-gray-800" strokeWidth="1" vectorEffect="non-scaling-stroke" />
            ))}
            {series.map((s, i) => (
              <path key={s.label} d={paths[i]} fill="none" className={s.className} strokeWidth="2" strokeDasharray={s.dashed ? '4 3' : undefined} strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
            ))}
          </svg>
          {hovered && (
            <>
              <div className="pointer-events-none absolute inset-y-0 w-px bg-gray-400/70" style={{ left: `${hoverLeft}%` }} />
              <div
                className="pointer-events-none absolute top-0 z-10 whitespace-nowrap rounded-md border border-gray-200 bg-white px-2 py-1 text-xs shadow-md dark:border-gray-700 dark:bg-gray-900"
                style={hoverLeft > 60 ? { right: `${100 - hoverLeft}%`, marginRight: 8 } : { left: `${hoverLeft}%`, marginLeft: 8 }}
              >
                <div className="text-gray-500 dark:text-gray-400">{formatTime(hovered.t, long)}</div>
                {series.map(s => {
                  const v = s.value(hovered)
                  return v === undefined ? null : <div key={s.label} className="tabular-nums text-gray-900 dark:text-gray-100">{s.label}: {format(v)}</div>
                })}
              </div>
            </>
          )}
          <div className="mt-1 flex justify-between text-[11px] text-gray-500 dark:text-gray-400" aria-hidden="true">
            <span>{formatTime(from, long)}</span>
            <span>{formatTime(to, long)}</span>
          </div>
        </div>
      </div>
    </div>
  )
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg bg-gray-100 p-3 dark:bg-gray-800">
      <div className="text-xs uppercase text-gray-500 dark:text-gray-400">{label}</div>
      <div className="mt-1 text-lg font-semibold tabular-nums text-gray-900 dark:text-white">{value}</div>
    </div>
  )
}

const CPU_SERIES: Series[] = [
  { label: 'Average', value: p => p.cpuAvg, className: 'stroke-blue-500' },
  { label: 'Peak', value: p => p.cpuMax, className: 'stroke-blue-300 dark:stroke-blue-800', dashed: true },
]
const MEMORY_SERIES: Series[] = [
  { label: 'Average', value: p => p.memoryAvg, className: 'stroke-purple-500' },
  { label: 'Peak', value: p => p.memoryMax, className: 'stroke-purple-300 dark:stroke-purple-800', dashed: true },
]
const DISK_SERIES: Series[] = [
  { label: 'Data folder', value: p => p.diskMB, className: 'stroke-amber-500' },
]

export function AnalyticsSection({ instance }: { instance: Instance }) {
  const { user } = useAuth()
  const [range, setRange] = useState<ResourceRange>('24h')

  const { data: settings } = useQuery({
    queryKey: ['analytics-settings'],
    queryFn: () => apiClient.getAnalyticsSettings(),
    staleTime: 60 * 1000,
  })

  const { data: history, isLoading, error } = useQuery({
    queryKey: ['resource-history', instance.id, range],
    queryFn: () => apiClient.getResourceHistory(instance.id, range),
    refetchInterval: query => {
      const resolution = query.state.data?.resolution
      if (resolution === 'hourly') return 5 * 60 * 1000
      return Math.max((settings?.sampleIntervalSeconds ?? 30) * 1000, 10_000)
    },
    placeholderData: previous => previous,
  })

  const summary = history?.summary
  const hasData = !!history && history.points.length > 0

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 className="flex items-center gap-2 text-base font-semibold text-gray-900 dark:text-white"><Activity className="h-4 w-4" />Resource usage</h3>
          {history && (
            <p className="text-xs text-gray-500 dark:text-gray-400">
              {history.resolution === 'raw' ? 'From raw samples' : 'From hourly rollups'}, one point per {formatDuration(history.bucketSeconds)}
            </p>
          )}
        </div>
        <div className="inline-flex rounded-md bg-gray-100 p-0.5 text-sm dark:bg-gray-800" role="group" aria-label="Time range">
          {RANGES.map(option => (
            <button
              key={option.value}
              type="button"
              aria-pressed={range === option.value}
              onClick={() => setRange(option.value)}
              className={cn('rounded px-2.5 py-1', range === option.value ? 'bg-white font-medium text-gray-900 shadow dark:bg-gray-950 dark:text-white' : 'text-gray-600 dark:text-gray-400')}
            >
              {option.label}
            </button>
          ))}
        </div>
      </div>

      {settings && !settings.enabled && (
        <div className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-200">
          Resource sampling is turned off, so no new data is being recorded.
          {user?.role === 'superadmin' && <> <Link to="/settings" className="font-medium underline">Turn it on in Settings</Link>.</>}
        </div>
      )}

      {error && <p className="text-sm text-red-600 dark:text-red-400">{(error as Error).message}</p>}

      {isLoading && !history && <div className="h-40 animate-pulse rounded-lg bg-gray-100 dark:bg-gray-800" aria-busy="true" />}

      {history && !hasData && (
        <div className="rounded-lg border border-dashed border-gray-300 p-6 text-center text-sm text-gray-600 dark:border-gray-700 dark:text-gray-300">
          No usage recorded in this range yet. Samples are taken every {settings?.sampleIntervalSeconds ?? 30} seconds while the instance is running.
        </div>
      )}

      {history && hasData && (
        <>
          {summary && (
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-5">
              <Stat label="Avg CPU" value={formatPercent(summary.cpuAvg)} />
              <Stat label="Peak CPU" value={formatPercent(summary.cpuMax)} />
              <Stat label="Avg memory" value={formatMemory(summary.memoryAvg)} />
              <Stat label="Peak memory" value={formatMemory(summary.memoryMax)} />
              <Stat label="Disk" value={formatMemory(summary.diskMB)} />
            </div>
          )}
          <UsageChart title="CPU" icon={<Cpu className="h-4 w-4" />} history={history} series={CPU_SERIES} format={formatPercent} ceiling={100} />
          <UsageChart title="Memory" icon={<MemoryStick className="h-4 w-4" />} history={history} series={MEMORY_SERIES} format={v => formatMemory(v)} />
          <UsageChart title="Disk" icon={<HardDrive className="h-4 w-4" />} history={history} series={DISK_SERIES} format={v => formatMemory(v)} />
        </>
      )}
    </div>
  )
}
