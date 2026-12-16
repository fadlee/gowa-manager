import { describe, expect, test } from 'bun:test'
import { changedFlagKeys, changesBySection, FLAG_SECTIONS } from '../src/lib/settingsSections'
import type { CliFlags } from '../src/types'

describe('changedFlagKeys', () => {
  test('no change for identical flags in a different key order', () => {
    const saved: CliFlags = { os: 'GowaManager', webhooks: ['https://a.example'], debug: false }
    const draft: CliFlags = { debug: false, webhooks: ['https://a.example'], os: 'GowaManager' }
    expect(changedFlagKeys(saved, draft)).toEqual([])
  })

  test('empty list or text equals unset', () => {
    expect(changedFlagKeys({}, { webhooks: [], autoReply: '', webhookEvents: undefined })).toEqual([])
  })

  test('false is a change from unset, because GOWA receives --debug=false', () => {
    expect(changedFlagKeys({}, { debug: false })).toEqual(['debug'])
  })

  test('reports changed, added and removed keys', () => {
    const saved: CliFlags = { webhookSecret: 'old', autoMarkRead: true }
    const draft: CliFlags = { webhookSecret: 'new', webhookEvents: ['message'] }
    expect(changedFlagKeys(saved, draft).sort()).toEqual(['autoMarkRead', 'webhookEvents', 'webhookSecret'])
  })
})

describe('changesBySection', () => {
  test('counts changes per section', () => {
    expect(changesBySection(['webhookSecret', 'webhookEvents', 'autoReply'])).toEqual({ access: 0, webhooks: 2, messaging: 1, system: 0 })
  })

  test('every CliFlags key belongs to exactly one section', () => {
    const keys: (keyof CliFlags)[] = [
      'accountValidation', 'basicAuth', 'os', 'webhooks', 'disabledWebhooks', 'autoMarkRead', 'autoReply',
      'basePath', 'debug', 'webhookSecret', 'webhookEvents', 'webhookIgnoreJids', 'webhookIncludeOutgoing',
    ]
    for (const key of keys) {
      expect(FLAG_SECTIONS.filter((section) => section.keys.includes(key))).toHaveLength(1)
    }
  })
})
