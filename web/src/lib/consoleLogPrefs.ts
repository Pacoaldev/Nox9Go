// Console Log wrap is a localStorage preference (lib/displayPrefs.ts and
// lib/compactNumber.ts shapes): no server round trip, read on boot, written on
// toggle. The operator asked for wrap to be the default and to stay on between
// sessions, so an absent key reads true rather than false.
const WRAP_PREF_KEY = 'consoleLogWrap'

export function readConsoleWrapPref(fallback = true): boolean {
  if (typeof localStorage === 'undefined') return fallback
  const stored = localStorage.getItem(WRAP_PREF_KEY)
  if (stored === '1') return true
  if (stored === '0') return false
  return fallback
}

export function writeConsoleWrapPref(on: boolean): void {
  if (typeof localStorage === 'undefined') return
  localStorage.setItem(WRAP_PREF_KEY, on ? '1' : '0')
}
