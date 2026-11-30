#!/usr/bin/env bun
/**
 * Pushes gateway data onto a PhoneBox panel.
 *
 * PhoneBox (https://github.com/ersinkoc/phonebox) turns an old phone into a desk
 * panel for one computer, and accepts values at `POST /api/push/<key>` that its
 * "Pushed value" widget renders. It knows nothing about this gateway, and this
 * gateway knows nothing about panels, so this script is the only bridge: it reads
 * the dashboard's own read-only API and pushes what it found.
 *
 * Credential: a paired device token (`x-9r-device-token`) is the intended one —
 * it can read exactly the five routes this script uses. An operator who would
 * rather not pair a phone can pass the CLI token instead.
 *
 *   NOX9GO_DEVICE_TOKEN=... bun scripts/phonebox-push.mjs
 *   NOX9GO_CLI_TOKEN=...    bun scripts/phonebox-push.mjs
 *
 * Environment:
 *   NOX9GO_URL      dashboard base, default http://127.0.0.1:20130
 *   PHONEBOX_URL    agent base,     default http://127.0.0.1:8765
 *   PUSH_INTERVAL   seconds between snapshot pushes, default 15
 *   STALE_TTL       seconds a pushed value survives without a refresh, default 90
 *   NOTIFY_ALERTS   0 disables phone notifications for new dashboard alerts
 *
 *   bun scripts/phonebox-push.mjs --notify-test   sends one test notification
 *
 * Keys pushed, each one a separate widget in PhoneBox:
 *   nox9go.health       gateway/database/tunnel state
 *   nox9go.today        requests and tokens since midnight
 *   nox9go.requests     requests in flight right now
 *   nox9go.flow         the combo in use, its members and their latencies
 *   nox9go.connections  the connections that need attention
 *   nox9go.panel        everything above in one payload, for the Custom HTML
 *                       widget in scripts/phonebox-widget/nox9go-panel.html
 */

const NOX9GO_URL = (process.env.NOX9GO_URL || 'http://127.0.0.1:20130').replace(/\/+$/, '')
const PHONEBOX_URL = (process.env.PHONEBOX_URL || 'http://127.0.0.1:8765').replace(/\/+$/, '')
const PUSH_INTERVAL_MS = Number(process.env.PUSH_INTERVAL || 15) * 1000
const STALE_TTL = Number(process.env.STALE_TTL || 90)
const NOTIFY_ALERTS = process.env.NOTIFY_ALERTS !== '0'

const deviceToken = (process.env.NOX9GO_DEVICE_TOKEN || '').trim()
const cliToken = (process.env.NOX9GO_CLI_TOKEN || '').trim()
if (!deviceToken && !cliToken) {
  console.error('Set NOX9GO_DEVICE_TOKEN (paired from the dashboard panel) or NOX9GO_CLI_TOKEN.')
  process.exit(2)
}

/** The credential header. A device token is read-only, which is all this needs. */
function authHeaders() {
  return deviceToken
    ? { 'x-9r-device-token': deviceToken }
    : { 'x-9r-cli-token': cliToken }
}

/** Live state, replaced on every SSE frame. */
const live = { active: [], recent: [], errorProvider: '' }
/** Snapshot state, refreshed on the poll interval. */
const snap = { status: null, connections: [], combos: [] }

function log(...parts) {
  console.log(new Date().toISOString(), ...parts)
}

async function gateway(path) {
  const res = await fetch(NOX9GO_URL + path, { headers: authHeaders() })
  if (!res.ok) throw new Error(`${path} answered ${res.status}`)
  return res.json()
}

/**
 * Pushes one value. `ttl` is the point: a pusher that dies leaves a number that
 * looks live forever, so every key expires on its own and the panel shows a gap
 * instead of a stale reading.
 */
async function push(key, payload) {
  const res = await fetch(`${PHONEBOX_URL}/api/push/${encodeURIComponent(key)}?ttl=${STALE_TTL}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  })
  if (!res.ok) throw new Error(`push ${key} answered ${res.status}`)
}

const numberFormat = new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 })

/**
 * Alerts already announced.
 *
 * Seeded on the first read without notifying: an install with 126 connections in
 * error would otherwise buzz the phone as soon as the bridge started, which is
 * the one moment the operator already knows.
 */
const seenAlerts = new Set()
let alertsSeeded = false

/** Identity of one alert: the same failure at a new timestamp is a new event. */
function alertKey(alert) {
  return [
    alert.connectionId || alert.provider || '',
    alert.model || '',
    alert.alertType || '',
    alert.timestamp || '',
  ].join('|')
}

/** POST /api/notify: a toast on the phone, with vibration. */
async function notify({ title, text, level = 'warn', seconds = 8 }) {
  const res = await fetch(`${PHONEBOX_URL}/api/notify`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title, text, level, vibrate: true, seconds }),
  })
  if (!res.ok) throw new Error(`notify answered ${res.status}`)
}

/**
 * Announces the alerts the dashboard bell shows, once each.
 *
 * The bell is the gateway's own judgement of what deserves attention; the phone
 * is where the operator is not looking at the dashboard, so a new alert is the
 * one thing worth a buzz. A read failure is logged and skipped: losing a
 * notification must never stop the panel from updating.
 */
async function pushAlerts() {
  if (!NOTIFY_ALERTS) return
  let response
  try {
    response = await gateway('/api/dashboard/alerts')
  } catch (err) {
    log('alert read failed:', err.message)
    return
  }
  const alerts = Array.isArray(response?.alerts) ? response.alerts : []
  const fresh = []
  for (const alert of alerts) {
    const key = alertKey(alert)
    if (seenAlerts.has(key)) continue
    seenAlerts.add(key)
    if (alertsSeeded) fresh.push(alert)
  }
  if (!alertsSeeded) {
    alertsSeeded = true
    log(`alerts: ${alerts.length} already open, nothing announced`)
    return
  }
  for (const alert of fresh.slice(0, 3)) {
    const name = alert.displayName || alert.connectionName || alert.provider || 'gateway'
    const what = alert.alertType === 'lock' ? 'locked' : `error${alert.status ? ' ' + alert.status : ''}`
    try {
      await notify({
        title: `${name} ${what}`,
        text: (alert.model || alert.message || '').slice(0, 160),
        level: alert.alertType === 'lock' ? 'warn' : 'error',
      })
      log(`notified: ${name} ${what}`)
    } catch (err) {
      log('notify failed:', err.message)
    }
  }
  if (fresh.length > 3) log(`alerts: ${fresh.length - 3} more announced only on the dashboard`)
}

function comboMembers(combo) {
  try {
    const parsed = JSON.parse(combo.models || '[]')
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}

/** The combo the live requests are running through, or the first configured one. */
function liveComboNames() {
  const names = new Set()
  for (const request of live.active) {
    if (request.comboName) names.add(request.comboName)
  }
  for (const request of live.recent.slice(0, 20)) {
    if (request.comboName) names.add(request.comboName)
  }
  return [...names]
}

function buildFlowPayload() {
  const names = liveComboNames()
  if (names.length === 0) {
    return { value: 'idle', sub: 'no combo in use', level: 'ok', items: [] }
  }
  const comboName = names[0]
  const combo = snap.combos.find((item) => item.name === comboName)
  const members = combo ? comboMembers(combo) : []

  const items = []
  for (const request of live.active.filter((item) => item.comboName === comboName)) {
    items.push({
      label: `${request.provider || '?'} · ${request.model || '?'}`,
      value: 'trying',
      level: 'warn',
    })
  }
  for (const request of live.recent.filter((item) => item.comboName === comboName).slice(0, 6)) {
    // The dashboard treats only `ok` as a success (ComboFlowCard's predicate);
    // anything else is a failure with its own label.
    const status = (request.status || '').toLowerCase()
    const failed = status !== 'ok'
    items.push({
      label: `${request.provider || '?'} · ${request.model || '?'}`,
      value: failed ? (status || 'failed') : request.latencyMs ? `${Math.round(request.latencyMs / 100) / 10}s` : 'answered',
      level: failed ? 'error' : 'ok',
    })
  }

  const trying = live.active.filter((item) => item.comboName === comboName).length
  const untouched = Math.max(members.length - new Set(
    [...live.active, ...live.recent]
      .filter((item) => item.comboName === comboName)
      .map((item) => item.model),
  ).size, 0)

  return {
    value: comboName,
    sub: `${trying} trying · ${untouched} not used yet · ${members.length} members`,
    level: trying > 0 ? 'warn' : 'ok',
    items: items.slice(0, 12),
  }
}

async function pushSnapshot() {
  const status = snap.status || {}
  const databaseOk = status.database?.ok === true
  const tunnel = status.tunnel || {}
  await push('nox9go.health', {
    value: 'online',
    sub: [
      databaseOk ? 'db ok' : 'db down',
      tunnel.enabled ? (tunnel.running ? 'tunnel up' : 'tunnel stopped') : 'no tunnel',
    ].join(' · '),
    level: databaseOk ? 'ok' : 'error',
  })

  const today = status.today || {}
  await push('nox9go.today', {
    value: `${numberFormat.format(today.requests || 0)} req`,
    sub: 'since midnight',
    level: 'ok',
    items: [
      { label: 'requests', value: numberFormat.format(today.requests || 0) },
      { label: 'tokens in', value: numberFormat.format(today.promptTokens || 0) },
      { label: 'tokens out', value: numberFormat.format(today.completionTokens || 0) },
    ],
  })

  const problems = snap.connections.filter(
    (item) => item.isActive !== 0 && (item.lastError || '').trim() !== '',
  )
  // A connection the operator turned off is a deliberate state, not a failure.
  const disabledCount = snap.connections.filter((item) => item.isActive === 0).length
  await push('nox9go.connections', {
    value: problems.length === 0 ? 'all healthy' : `${problems.length} need attention`,
    sub: disabledCount > 0
      ? `${snap.connections.length} configured · ${disabledCount} off`
      : `${snap.connections.length} configured`,
    level: problems.length === 0 ? 'ok' : 'warn',
    items: problems.slice(0, 10).map((item) => ({
      label: item.displayName || item.name || item.provider,
      value: 'error',
      level: 'error',
    })),
  })
}

/**
 * Everything the Custom HTML widget draws, in one payload.
 *
 * The per-key values above exist so a bare "Pushed value" widget works with no
 * code; this one exists so a widget that *is* code can lay the same readings out
 * instead of letting five tiny boxes each scroll on their own.
 */
function buildPanelPayload() {
  const status = snap.status || {}
  const today = status.today || {}
  const comboName = liveComboNames()[0] || ''
  const combo = snap.combos.find((item) => item.name === comboName)
  const members = combo ? comboMembers(combo) : []

  const memberRows = members.map((member) => {
    const [providerPart, ...rest] = String(member).split('/')
    const model = rest.join('/') || String(member)
    const provider = rest.length > 0 ? providerPart : ''
    // Match on the model id, then prefer the row whose provider names this
    // member: `deepseek-v4.1-flash` is served by several seats, and a loose
    // match gave every one of them the same latency.
    const matches = (item) => item.comboName === comboName && item.model === model
    const preferProvider = (item) => {
      const recentProvider = String(item.provider || '').toLowerCase()
      const memberProvider = String(provider).toLowerCase()
      return recentProvider !== '' && memberProvider !== '' &&
        (recentProvider.includes(memberProvider) || memberProvider.includes(recentProvider))
    }
    const pick = (rows) => rows.find(preferProvider) || rows[0]
    const active = pick(live.active.filter(matches))
    const finished = pick(live.recent.filter(matches))
    const finishedStatus = (finished?.status || '').toLowerCase()
    return {
      provider,
      model,
      status: active ? 'trying' : finished ? (finishedStatus === 'ok' ? 'answered' : 'failed') : 'unused',
      latencyMs: finished?.latencyMs || 0,
    }
  })

  const disabledCount = snap.connections.filter((item) => item.isActive === 0).length
  const errored = snap.connections.filter(
    (item) => item.isActive !== 0 && (item.lastError || '').trim() !== '',
  )
  const problems = errored
    .slice(0, 6)
    .map((item) => ({
      name: item.displayName || item.name || item.provider,
      reason: 'error',
    }))

  return {
    at: new Date().toISOString(),
    health: {
      gateway: true,
      database: status.database?.ok === true,
      tunnel: status.tunnel?.enabled ? (status.tunnel?.running ? 'up' : 'stopped') : 'off',
    },
    today: {
      requests: today.requests || 0,
      promptTokens: today.promptTokens || 0,
      completionTokens: today.completionTokens || 0,
    },
    requests: { active: live.active.length, errorProvider: live.errorProvider || '' },
    flow: {
      combo: comboName,
      members: memberRows,
      trying: memberRows.filter((row) => row.status === 'trying').length,
      remaining: memberRows.filter((row) => row.status === 'unused').length,
    },
    connections: {
      total: snap.connections.length,
      problems,
      errorCount: errored.length,
      disabledCount,
    },
  }
}

async function pushPanel() {
  await push('nox9go.panel', buildPanelPayload())
}

async function pushLive() {
  await push('nox9go.requests', {
    value: `${live.active.length} in flight`,
    sub: live.errorProvider ? `last failure: ${live.errorProvider}` : 'no failures',
    level: live.errorProvider ? 'warn' : 'ok',
    items: live.active.slice(0, 10).map((item) => ({
      label: `${item.provider || '?'} · ${item.model || '?'}`,
      value: String(item.count || 1),
      level: 'warn',
    })),
  })
  await push('nox9go.flow', buildFlowPayload())
  await pushPanel()
}

async function refreshSnapshot() {
  // The two reads are separate on purpose: a combo list the credential cannot
  // see must not blank the health and connection widgets, which are the ones an
  // operator reads when something is wrong.
  try {
    const [status, connections] = await Promise.all([
      gateway('/api/dashboard/status'),
      gateway('/api/connections'),
    ])
    snap.status = status
    snap.connections = Array.isArray(connections) ? connections : []
  } catch (err) {
    log('snapshot failed:', err.message)
    snap.status = null
    await push('nox9go.health', { value: 'unreachable', sub: err.message, level: 'error' })
    return
  }
  try {
    const comboResponse = await gateway('/api/combos')
    // GET /api/combos answers a bare array today; the object form is accepted so
    // a later shape change does not silently empty the flow widget.
    snap.combos = Array.isArray(comboResponse)
      ? comboResponse
      : Array.isArray(comboResponse?.combos)
        ? comboResponse.combos
        : []
  } catch (err) {
    log('combo list unavailable:', err.message)
    snap.combos = []
  }
  await pushSnapshot()
  await pushLive().catch((err) => log('live push failed:', err.message))
  await pushPanel().catch((err) => log('panel push failed:', err.message))
  await pushAlerts().catch((err) => log('alert cycle failed:', err.message))
}

/**
 * Reads the usage stream for as long as the process lives.
 *
 * The whole point of the stream is that the panel updates when a request starts,
 * not on the next poll: an "in flight" counter that lags 15 s is the number that
 * made the phone useless. A dropped stream reconnects; the snapshot poll keeps
 * the panel honest meanwhile.
 */
async function followUsageStream() {
  for (;;) {
    try {
      const res = await fetch(`${NOX9GO_URL}/api/usage/stream`, { headers: authHeaders() })
      if (!res.ok) throw new Error(`usage/stream answered ${res.status}`)
      const reader = res.body?.getReader()
      if (!reader) throw new Error('usage/stream carried no body')
      const decoder = new TextDecoder()
      let buffer = ''
      for (;;) {
        const { done, value } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split('\n')
        buffer = lines.pop() || ''
        for (const line of lines) {
          if (!line.startsWith('data: ')) continue
          try {
            const frame = JSON.parse(line.slice(6))
            live.active = frame.activeRequests || []
            live.recent = frame.recentRequests || []
            live.errorProvider = frame.errorProvider || ''
            await pushLive()
          } catch (err) {
            log('bad stream frame:', err.message)
          }
        }
      }
    } catch (err) {
      log('stream dropped:', err.message)
    }
    await new Promise((resolve) => setTimeout(resolve, 3000))
  }
}

if (process.argv.includes('--notify-test')) {
  await notify({
    title: 'NOX9GO bridge',
    text: 'Notifications reach this phone. New dashboard alerts will arrive like this.',
    level: 'ok',
    seconds: 6,
  })
  log('test notification sent')
  process.exit(0)
}

log(`pushing ${NOX9GO_URL} -> ${PHONEBOX_URL} every ${PUSH_INTERVAL_MS / 1000}s (values expire in ${STALE_TTL}s)`)
await refreshSnapshot()
setInterval(refreshSnapshot, PUSH_INTERVAL_MS)
await followUsageStream()
