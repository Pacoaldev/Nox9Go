import { describe, expect, it } from 'bun:test'
import { getRemainingPercentage, parseQuotaData } from './types'

// GitHub Copilot reports a quota snapshot's own `unlimited` flag
// (`addGitHubSnapshot` in internal/handlers/dashboard/usage_extra_providers.go).
// The frontend `case 'github'` rebuilt every row from `used`/`total` and dropped
// the flag, so an unlimited plan arrived as {used: 0, total: 0} and the card
// painted it as 0% remaining — the same red as a drained account.
describe('github quota normalization', () => {
  function snapshot(unlimited: boolean, entitlement: number, remaining: number) {
    return {
      used: Math.max(0, entitlement - remaining),
      total: entitlement,
      remaining,
      remainingPercentage: entitlement > 0 ? (remaining / entitlement) * 100 : 0,
      resetAt: '2026-12-01T00:00:00Z',
      unlimited,
    }
  }

  it('keeps an unlimited chat snapshot unlimited instead of exhausted', () => {
    const rows = parseQuotaData('github', { quotas: { chat: snapshot(true, 0, 0) } })

    expect(rows).toHaveLength(1)
    expect(rows[0].unlimited).toBe(true)
  })

  it('keeps both unlimited chat and completions snapshots unlimited', () => {
    const rows = parseQuotaData('github', {
      quotas: {
        chat: snapshot(true, 0, 0),
        completions: snapshot(true, 0, 0),
      },
    })

    expect(rows.map((row) => row.name)).toEqual(['chat', 'completions'])
    expect(rows.map((row) => row.unlimited)).toEqual([true, true])
  })

  it('leaves an exhausted metered snapshot exhausted', () => {
    const rows = parseQuotaData('github', { quotas: { chat: snapshot(false, 300, 0) } })

    expect(rows).toHaveLength(1)
    expect(rows[0].unlimited).toBe(false)
    expect(getRemainingPercentage(rows[0])).toBe(0)
  })
})
