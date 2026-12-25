import { describe, expect, test } from 'bun:test'
import { getInstanceHealth } from '../src/lib/instanceHealth'
import { countFilters, buildRows, rowSubtitle } from '../src/components/workspace/model'
import type { Instance } from '../src/types'

const instance = (status: string): Instance => ({
  id: 1, key: 'KEY00001', name: 'one', port: 8000, status, config: '{}', gowa_version: 'latest',
  error_message: status === 'failed' ? 'exit status 1: port in use' : null, created_at: '', updated_at: '',
})

describe('getInstanceHealth', () => {
  // Every state of internal/supervisor/model.go.
  test.each([
    ['stopped', 'stopped', false],
    ['starting', 'starting', false],
    ['running', 'running', false],
    ['stopping', 'stopping', false],
    ['failed', 'error', true],
  ] as const)('maps the backend status %s to %s', (status, state, needsAttention) => {
    const health = getInstanceHealth(instance(status), undefined)
    expect(health.state).toBe(state)
    expect(health.needsAttention).toBe(needsAttention)
  })

  test('reports an unexpected status as unknown', () => {
    expect(getInstanceHealth(instance('constructor'), undefined).state).toBe('unknown')
    expect(getInstanceHealth(instance('something'), undefined).state).toBe('unknown')
  })
})

test('a crashed instance is counted and shows its reason', () => {
  const rows = buildRows([instance('failed')], new Map())
  expect(countFilters(rows)).toMatchObject({ error: 1, attention: 1, running: 0, stopped: 0 })
  expect(rowSubtitle(rows[0])).toBe('exit status 1: port in use')
})
