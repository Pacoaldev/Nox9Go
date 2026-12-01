import type { ActiveTab } from './router'

/**
 * What a browser is allowed to reach, decided by the credential it holds.
 *
 * There are three credentials and they are not interchangeable:
 *
 * - a dashboard session cookie (`session`): the operator, the whole dashboard;
 * - a paired device token (`device`): a read-only phone credential. The server
 *   gate (internal/middleware/dashboard_auth.go) admits it to the panel reads
 *   and refuses everything else, including every write;
 * - nothing (`anonymous`): the login screen.
 *
 * The SPA used to collapse the first two into one boolean — a stored device
 * token counted as "logged in" (`App.svelte`), so a browser that had once
 * paired a phone rendered the full sidebar and every admin view. The server
 * then refused each of those reads with `403 Forbidden: a device token is
 * read-only`, and the Quota Tracker drew that refusal as the body of every
 * card. The rule this module encodes: a password session is how you enter the
 * dashboard, a device token is a secondary, narrow credential that never
 * stands in for one.
 */
export type AccessMode = 'session' | 'device' | 'anonymous'

/** The one dashboard screen a device credential reaches. */
export const DEVICE_MODE_TAB: ActiveTab = 'panel'

export interface AccessModeInput {
  /** The server says this install requires a login. */
  requireLogin: boolean
  /** `authStatus.authenticated`: the session cookie verified server-side. */
  sessionAuthenticated: boolean
  /** The device token this browser stored, empty when it has none. */
  deviceToken: string
}

/**
 * Which mode this browser is in. With login off the install is open, so a
 * stored token changes nothing; with a session the operator credential wins,
 * which is what makes the token secondary.
 */
export function resolveAccessMode(input: AccessModeInput): AccessMode {
  if (!input.requireLogin) return 'session'
  if (input.sessionAuthenticated) return 'session'
  if (input.deviceToken !== '') return 'device'
  return 'anonymous'
}

/** Whether a tab may render under this mode. Fails closed: unknown ids are refused. */
export function isTabAllowed(mode: AccessMode, tab: ActiveTab): boolean {
  switch (mode) {
    case 'session':
      return true
    case 'device':
      // The login screen stays reachable, or a paired phone could never be
      // turned into an operator session.
      return tab === DEVICE_MODE_TAB || tab === 'login'
    case 'anonymous':
      return tab === 'login'
  }
}
