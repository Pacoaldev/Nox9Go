// Bun has no DOM storage; consoleLogPrefs guards on `typeof localStorage`, so a
// descriptor swap is the closest thing to a real browser here (see
// compactNumber.test.ts for the original pattern).
import { afterEach, describe, expect, it } from 'bun:test'
import { readConsoleWrapPref, writeConsoleWrapPref } from './consoleLogPrefs'

const WRAP_KEY = 'consoleLogWrap'

const fakeStorage = new Map<string, string>()

afterEach(() => {
  fakeStorage.clear()
  if (typeof (globalThis as Record<string, unknown>).__realLocalStorage === 'undefined') {
    Reflect.deleteProperty(globalThis, 'localStorage')
  }
})

function installFake() {
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    get() {
      return {
        getItem: (k: string) => fakeStorage.get(k) ?? null,
        setItem: (k: string, v: string) => void fakeStorage.set(k, v),
        removeItem: (k: string) => void fakeStorage.delete(k),
      }
    },
  })
}

describe('readConsoleWrapPref', () => {
  it('defaults to ON when nothing was ever stored', () => {
    installFake()
    expect(readConsoleWrapPref()).toBe(true)
  })

  it('accepts an explicit default for the initial value', () => {
    installFake()
    expect(readConsoleWrapPref(false)).toBe(false)
  })

  it('reads the stored choice back', () => {
    installFake()
    fakeStorage.set(WRAP_KEY, '1')
    expect(readConsoleWrapPref()).toBe(true)
    fakeStorage.set(WRAP_KEY, '0')
    expect(readConsoleWrapPref()).toBe(false)
  })

  it('treats an unparsable stored value as the default instead of crashing', () => {
    installFake()
    fakeStorage.set(WRAP_KEY, 'bogus')
    expect(readConsoleWrapPref()).toBe(true)
  })

  it('survives a missing localStorage like SSR', () => {
    Reflect.deleteProperty(globalThis, 'localStorage')
    expect(readConsoleWrapPref()).toBe(true)
  })
})

describe('writeConsoleWrapPref', () => {
  it('round-trips an OFF choice that readConsoleWrapPref can read back', () => {
    installFake()
    writeConsoleWrapPref(false)
    expect(fakeStorage.get(WRAP_KEY)).toBe('0')
    expect(readConsoleWrapPref()).toBe(false)
  })

  it('is a no-op without localStorage', () => {
    Reflect.deleteProperty(globalThis, 'localStorage')
    expect(() => writeConsoleWrapPref(false)).not.toThrow()
  })
})
