import { describe, expect, it } from 'bun:test'
import { DEVICE_MODE_TAB, isTabAllowed, resolveAccessMode } from './accessMode'
import type { ActiveTab } from './router'

const EVERY_TAB: ActiveTab[] = [
  'login',
  'endpoint',
  'connections',
  'combos',
  'analytics',
  'combo-flow',
  'panel',
  'quota',
  'token-saver',
  'usage-cache',
  'usage-compression',
  'cli-tools',
  'media-embedding',
  'media-image',
  'media-tts',
  'media-stt',
  'media-video',
  'media-systemone',
  'media-web',
  'channels',
  'development',
  'proxy-pools',
  'skills',
  'console-log',
  'terminal',
  'settings',
  'security',
  'plans',
  'keys',
]

describe('resolveAccessMode', () => {
  it('makes a stored device token a read-only device mode, never a login', () => {
    expect(
      resolveAccessMode({ requireLogin: true, sessionAuthenticated: false, deviceToken: 'abc' }),
    ).toBe('device')
  })

  it('keeps the operator session authoritative when a device token is also stored', () => {
    expect(
      resolveAccessMode({ requireLogin: true, sessionAuthenticated: true, deviceToken: 'abc' }),
    ).toBe('session')
  })

  it('ignores a stored device token when login is off', () => {
    expect(
      resolveAccessMode({ requireLogin: false, sessionAuthenticated: false, deviceToken: 'abc' }),
    ).toBe('session')
  })

  it('treats a browser with no credential as anonymous', () => {
    expect(
      resolveAccessMode({ requireLogin: true, sessionAuthenticated: false, deviceToken: '' }),
    ).toBe('anonymous')
  })
})

describe('isTabAllowed', () => {
  it('lets a device credential reach the panel and the login screen only', () => {
    expect(DEVICE_MODE_TAB).toBe('panel')
    expect(isTabAllowed('device', 'panel')).toBe(true)
    expect(isTabAllowed('device', 'login')).toBe(true)
    for (const tab of ['quota', 'settings', 'connections', 'analytics', 'security'] as ActiveTab[]) {
      expect(isTabAllowed('device', tab)).toBe(false)
    }
  })

  it('leaves every dashboard tab to a session', () => {
    for (const tab of EVERY_TAB) {
      expect(isTabAllowed('session', tab)).toBe(true)
    }
  })

  it('sends an anonymous browser to the login screen and nowhere else', () => {
    expect(isTabAllowed('anonymous', 'login')).toBe(true)
    for (const tab of EVERY_TAB.filter((t) => t !== 'login')) {
      expect(isTabAllowed('anonymous', tab)).toBe(false)
    }
  })
})
