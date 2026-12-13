function parseVersionParts(version: string): [number, number, number] | null {
  const match = version.trim().replace(/^v/i, '').match(/^(\d+)(?:\.(\d+))?(?:\.(\d+))?/)
  if (!match) return null

  return [
    Number(match[1]),
    Number(match[2] ?? 0),
    Number(match[3] ?? 0),
  ]
}

// compareVersions compares two "vX.Y.Z" versions. It returns null when either
// one cannot be parsed (e.g. "latest").
export function compareVersions(a: string, b: string): number | null {
  const left = parseVersionParts(a)
  const right = parseVersionParts(b)
  if (!left || !right) return null
  for (let index = 0; index < left.length; index += 1) {
    if (left[index] !== right[index]) return left[index] > right[index] ? 1 : -1
  }
  return 0
}

export function hasNewerVersion(currentVersion: string | null | undefined, latestVersion: string | null | undefined): boolean {
  const current = currentVersion ? currentVersion.trim().replace(/^v/i, '') : ''
  const latest = latestVersion ? latestVersion.trim().replace(/^v/i, '') : ''

  if (!current || !latest || current === 'latest' || current === latest) return false

  return compareVersions(latest, current) === 1
}

export function parseMajorVersion(version: string): number | null {
  const parts = parseVersionParts(version)
  return parts ? parts[0] : null
}

export interface MajorVersionGroup<T extends { version: string; installed: boolean }> {
  major: number
  label: string
  versions: T[]
}

export interface GroupVersionsOptions {
  perMajorLimit?: number
  maxMajors?: number
  selectedVersion?: string
}

// groupVersionsByMajor merges available and installed concrete releases into
// major-version groups (e.g. v10, v9, v8) sorted newest-first, keeping up to
// maxMajors recent major lines and perMajorLimit recent releases per major line
// (plus any installed or currently selected versions).
export function groupVersionsByMajor<T extends { version: string; installed: boolean }>(
  available: T[],
  installed: T[],
  options: GroupVersionsOptions = {},
): MajorVersionGroup<T>[] {
  const { perMajorLimit = 5, maxMajors = 3, selectedVersion } = options
  const byVersion = new Map<string, T>()

  for (const item of available) {
    if (item.version === 'latest') continue
    byVersion.set(item.version, item)
  }
  for (const item of installed) {
    if (item.version === 'latest') continue
    const existing = byVersion.get(item.version)
    byVersion.set(item.version, existing ? { ...existing, ...item, installed: true } : item)
  }

  const byMajor = new Map<number, T[]>()
  for (const item of byVersion.values()) {
    const major = parseMajorVersion(item.version)
    if (major === null) continue
    const list = byMajor.get(major) ?? []
    list.push(item)
    byMajor.set(major, list)
  }

  const sortedMajors = Array.from(byMajor.keys()).sort((a, b) => b - a)
  const keptMajors = new Set<number>(sortedMajors.slice(0, maxMajors))
  for (const major of sortedMajors) {
    const list = byMajor.get(major) ?? []
    if (list.some(v => v.installed || v.version === selectedVersion)) {
      keptMajors.add(major)
    }
  }

  return sortedMajors
    .filter(major => keptMajors.has(major))
    .map(major => {
      const sorted = [...(byMajor.get(major) ?? [])].sort((a, b) => (compareVersions(b.version, a.version) ?? 0))
      const picked = sorted.filter((item, index) => (
        index < perMajorLimit || item.installed || item.version === selectedVersion
      ))
      return {
        major,
        label: `v${major}`,
        versions: picked,
      }
    })
}
