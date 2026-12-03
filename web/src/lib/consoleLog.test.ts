import { describe, expect, it } from 'bun:test'
import {
  collectErrorGroups,
  collectTags,
  compileSearch,
  countByLevel,
  downloadFilename,
  entryTag,
  extractReqId,
  filterEntries,
  formatClock,
  formatRelative,
  highlightParts,
  splitTag,
  stripAnsi,
  toConsoleEntry,
  toPlainText,
  type LogLevel,
  type RawConsoleEntry,
} from './consoleLog'

const entry = (overrides: RawConsoleEntry = {}, seq = 0, receivedAt?: number) =>
  toConsoleEntry(overrides, seq, receivedAt)

describe('toConsoleEntry', () => {
  // The server stamp is authoritative: a message whose text happens to say
  // "error" inside a debug row must stay debug.
  it('trusts the level the server stamped', () => {
    const cases: Array<[string, LogLevel]> = [
      ['debug', 'debug'],
      ['info', 'info'],
      ['warn', 'warn'],
      ['error', 'error'],
    ]
    for (const [level, want] of cases) {
      expect(entry({ level, line: `WRN whatever` }).level).toBe(want)
    }
  })

  it('falls back to a text prefix when the server sends no level', () => {
    const cases: Array<[string, LogLevel]> = [
      ['ERR [chat] resolve model failed', 'error'],
      ['ERROR [chat] boom', 'error'],
      ['WRN [combo] skip locked connection', 'warn'],
      ['WARN [proxy] pool inactive', 'warn'],
      ['DBG [proxy] routing requests', 'debug'],
      ['INF [usage] logged', 'info'],
      ['INFO [usage] logged', 'info'],
      ['2026/10/03 18:39:32 ERR [chat] boom', 'error'],
      ['2026/10/03 18:39:32 INF [usage] logged', 'info'],
    ]
    for (const [line, want] of cases) {
      expect(entry({ line }).level).toBe(want)
    }
  })

  // The old view painted everything it could not parse green, which read as
  // "everything succeeded" on a page whose whole job is spotting failures.
  it('treats unrecognised plain output as info, not error', () => {
    expect(entry({ line: 'panic: runtime error: index out of range' }).level).toBe('info')
    expect(entry({ line: 'listening on 20130' }).level).toBe('info')
    expect(entry({}).level).toBe('info')
  })

  it('does not mistake a message that merely contains a level word', () => {
    expect(entry({ line: 'ERR [usage] model=error-model retried' }).level).toBe('error')
    expect(entry({ line: 'handle error-classification failure' }).level).toBe('info')
    expect(entry({ line: 'WARN' }).level).toBe('info')
  })

  it('prefers the JSON body timestamp over the arrival stamp', () => {
    const parsed = entry({
      time: '2026-10-03T07:00:00.000000000Z',
      level: 'warn',
      line: '{"time":"2026-10-03T09:30:00.5Z","level":"error","tag":"proxy","msg":"pool down"}',
    })
    expect(parsed.time).toBe('2026-10-03T09:30:00.5Z')
    expect(parsed.level).toBe('warn')
    expect(parsed.line).toContain('pool down')
  })

  it('reads level and time out of a JSON log line when the envelope has neither', () => {
    const parsed = entry({ line: '{"time":"2026-10-03T09:30:00Z","level":"error","msg":"boom"}' })
    expect(parsed.level).toBe('error')
    expect(parsed.time).toBe('2026-10-03T09:30:00Z')
  })

  it('survives a truncated brace line instead of swallowing it', () => {
    const parsed = entry({ line: '{"time":"2026-10-03T09:30:00Z","level":"err' })
    expect(parsed.level).toBe('info')
    expect(parsed.line).toContain('"level":"err')
  })

  it('strips ANSI that survived a non-logger print', () => {
    expect(entry({ line: '\u001b[32mINF\u001b[0m [request] GET / status=200' }).line).toBe(
      'INF [request] GET / status=200'
    )
  })

  it('falls back to the receive clock when no time was stamped', () => {
    const received = Date.parse('2026-10-03T11:22:33.444Z')
    expect(entry({ line: 'INF [x] y' }, 7, received).time).toBe('2026-10-03T11:22:33.444Z')
  })

  it('rejects a non-string level rather than trusting it', () => {
    expect(entry({ level: 42, line: 'ERR boom' }).level).toBe('error')
    expect(entry({ level: null, line: 'boom' }).level).toBe('info')
  })

  it('carries the sequence number for stable ordering', () => {
    expect(entry({ line: 'a' }, 12).seq).toBe(12)
  })
})

describe('countByLevel', () => {
  it('counts every level present', () => {
    const rows = [
      entry({ level: 'error' }),
      entry({ level: 'error' }),
      entry({ level: 'warn' }),
      entry({ level: 'info' }),
    ]
    expect(countByLevel(rows)).toEqual({ debug: 0, info: 1, warn: 1, error: 2 })
  })

  it('returns zeroes for an empty buffer', () => {
    expect(countByLevel([])).toEqual({ debug: 0, info: 0, warn: 0, error: 0 })
  })
})

describe('filterEntries', () => {
  const rows = [
    entry({ line: 'INF [usage] logged provider=deepseek' }, 0),
    entry({ line: 'ERR [chat] resolve model failed model=x' }, 1),
    entry({ line: 'WRN [combo] skip unhealthy' }, 2),
  ]

  it('matches case-insensitively on the line body', () => {
    expect(filterEntries(rows, 'PROVIDER=deepseek')).toHaveLength(1)
    expect(filterEntries(rows, 'model=')).toHaveLength(1)
  })

  it('returns everything for an empty or whitespace query', () => {
    expect(filterEntries(rows, '')).toHaveLength(3)
    expect(filterEntries(rows, '   ')).toHaveLength(3)
  })

  it('returns nothing when no line matches', () => {
    expect(filterEntries(rows, 'antigravity')).toEqual([])
  })
})

describe('compileSearch / filterEntries options', () => {
  const rows = [
    entry({ line: 'INF [usage] provider=DeepSeek' }, 0),
    entry({ line: 'ERR [chat] model=deepseek-v3' }, 1),
  ]

  it('folds case by default', () => {
    expect(filterEntries(rows, { query: 'DEEPSEEK' })).toHaveLength(2)
  })

  it('respects caseSensitive', () => {
    expect(filterEntries(rows, { query: 'DeepSeek', caseSensitive: true })).toHaveLength(1)
  })

  it('treats the query literally when regex is off', () => {
    // A dot must match a dot, not any character.
    const dotted = [entry({ line: 'a.b' }, 0), entry({ line: 'axb' }, 1)]
    expect(filterEntries(dotted, { query: 'a.b' })).toHaveLength(1)
  })

  it('matches by pattern in regex mode', () => {
    expect(filterEntries(rows, { query: 'provider|model=', regex: true })).toHaveLength(2)
    expect(filterEntries(rows, { query: 'model=\\w+-v\\d', regex: true })).toHaveLength(1)
  })

  it('reports an invalid regex instead of throwing', () => {
    const matcher = compileSearch({ query: '[unclosed', regex: true })
    expect(matcher.invalid).toBe(true)
    expect(matcher.regex).toBeNull()
  })
})

describe('highlightParts', () => {
  it('marks every occurrence of the search', () => {
    const matcher = compileSearch({ query: 'deep' })
    const parts = highlightParts('deep provider=DeepSeek deep', matcher)
    const hits = parts.filter((p) => p.hit).map((p) => p.text.toLowerCase())
    expect(hits).toEqual(['deep', 'deep', 'deep'])
  })

  it('returns the whole line unmarked for an empty query', () => {
    const parts = highlightParts('plain line', compileSearch(''))
    expect(parts).toEqual([{ text: 'plain line', hit: false }])
  })
})

describe('collectTags / entryTag', () => {
  it('counts tags most frequent first', () => {
    const rows = [
      entry({ line: 'INF [usage] a' }, 0),
      entry({ line: 'INF [usage] b' }, 1),
      entry({ line: 'ERR [chat] c' }, 2),
      entry({ line: 'no tag here' }, 3),
    ]
    expect(collectTags(rows)).toEqual([
      { tag: 'usage', count: 2 },
      { tag: 'chat', count: 1 },
    ])
    expect(entryTag('INF [usage] a')).toBe('usage')
    expect(entryTag('no tag here')).toBe('')
  })
})

describe('extractReqId', () => {
  it('reads the id from text and JSON lines', () => {
    expect(extractReqId('INF [chat] req_id=req_ab12cd done')).toBe('req_ab12cd')
    expect(extractReqId('{"level":"INF","msg":"x","req_id":"req_ff00"}')).toBe('req_ff00')
  })

  it('returns null when there is no request id', () => {
    expect(extractReqId('INF [usage] logged')).toBeNull()
  })
})

describe('formatRelative', () => {
  it('renders a signed delta against the base instant', () => {
    const base = Date.parse('2026-10-03T07:00:00.000Z')
    expect(formatRelative('2026-10-03T07:00:00.250Z', base)).toBe('+250ms')
    expect(formatRelative('2026-10-03T07:00:01.500Z', base)).toBe('+1.50s')
    expect(formatRelative('2026-10-03T06:59:59.000Z', base)).toBe('-1.00s')
  })
})

describe('formatClock', () => {
  it('renders sub-second precision in local time', () => {
    expect(formatClock(new Date(2026, 9, 3, 7, 8, 9, 45).toISOString())).toBe('07:08:09.045')
  })

  it('marks an unparsable stamp instead of printing NaN', () => {
    expect(formatClock('not-a-time')).toBe('--:--:--.---')
    expect(formatClock('')).toBe('--:--:--.---')
  })
})

describe('splitTag', () => {
  it('separates the subsystem tag from the message', () => {
    expect(splitTag('INF [usage] logged provider=x')).toEqual({
      tag: 'usage',
      message: 'logged provider=x',
    })
  })

  it('returns null when the line has no leading tag', () => {
    expect(splitTag('plain output with [brackets] inside')).toBeNull()
    expect(splitTag('')).toBeNull()
  })
})

describe('toPlainText', () => {
  it('exports one timestamped, levelled row per line', () => {
    const rows = [
      toConsoleEntry({ level: 'info', line: 'INF [usage] logged' }, 0, Date.parse('2026-10-03T07:08:09.045Z')),
      toConsoleEntry({ level: 'error', line: 'ERR [chat] boom' }, 1, Date.parse('2026-10-03T07:08:09.046Z')),
    ]
    expect(toPlainText(rows)).toBe(
      '07:08:09.045 INFO INF [usage] logged\n07:08:09.046 ERROR ERR [chat] boom'
    )
  })

  it('exports an empty buffer as an empty string', () => {
    expect(toPlainText([])).toBe('')
  })
})

describe('stripAnsi', () => {
  it('leaves plain text untouched', () => {
    expect(stripAnsi('INF [usage] logged')).toBe('INF [usage] logged')
  })
})

const errEntry = (line: string, seq: number, receivedAt?: number) =>
  entry({ level: 'error', line }, seq, receivedAt)

describe('collectErrorGroups', () => {
  it('yields nothing when no buffered line is an error', () => {
    const rows = [
      entry({ line: 'INF [usage] logged' }, 0),
      entry({ line: 'WRN [combo] skip' }, 1),
      entry({ line: 'plain panic-ish text' }, 2),
    ]
    expect(collectErrorGroups(rows)).toEqual([])
  })

  it('groups repeated identical errors into one card with first and last times', () => {
    const rows = [
      errEntry('ERR [db] no such key 170', 0, Date.parse('2026-10-03T07:00:01Z')),
      errEntry('ERR [db] no such key 170', 1, Date.parse('2026-10-03T07:00:03Z')),
      errEntry('ERR [db] no such key 170', 2, Date.parse('2026-10-03T07:00:02Z')),
    ]
    const groups = collectErrorGroups(rows)
    expect(groups).toHaveLength(1)
    expect(groups[0].count).toBe(3)
    expect(groups[0].firstTime).toBe('2026-10-03T07:00:01.000Z')
    expect(groups[0].lastTime).toBe('2026-10-03T07:00:03.000Z')
    expect(groups[0].tag).toBe('db')
    expect(groups[0].message).toBe('no such key 170')
  })

  it('makes one card per distinct message and lists the most recent first', () => {
    const rows = [
      errEntry('ERR [db] no such key 170', 0, Date.parse('2026-10-03T07:00:01Z')),
      errEntry('ERR [proxy] upstream 500 connection refused provider=deepseek', 1, Date.parse('2026-10-03T07:00:02Z')),
    ]
    const groups = collectErrorGroups(rows)
    expect(groups.map((g) => g.message)).toEqual([
      'upstream 500 connection refused provider=deepseek',
      'no such key 170',
    ])
  })

  it('extracts the fields an operator needs to locate the error', () => {
    const rows = [
      errEntry(
        'ERR [proxy] upstream failed provider=opencode-go model=deepseek-v4.1-flash status=500 req_id=req_ab12cd',
        0,
        Date.parse('2026-10-03T07:00:01Z')
      ),
    ]
    const [group] = collectErrorGroups(rows)
    expect(group.provider).toBe('opencode-go')
    expect(group.model).toBe('deepseek-v4.1-flash')
    expect(group.status).toBe('500')
    expect(group.reqId).toBe('req_ab12cd')
    expect(group.sample).toContain('upstream failed')
  })

  it('leaves absent fields empty instead of guessing from words in the message', () => {
    const rows = [errEntry('ERR [db] no such key 170', 0)]
    const [group] = collectErrorGroups(rows)
    expect(group.provider).toBe('')
    expect(group.model).toBe('')
    expect(group.status).toBe('')
    expect(group.reqId).toBeNull()
  })

  it('reads provider and model out of a JSON error line too', () => {
    const rows = [
      errEntry(
        '{"time":"2026-10-03T07:00:01Z","level":"error","msg":"upstream boom","provider":"deepseek","model":"d-v3","status":502,"req_id":"req_ff00"}',
        0,
        Date.parse('2026-10-03T07:00:01Z')
      ),
    ]
    // The JSON body is the line here; the fields live in the raw JSON text.
    const [group] = collectErrorGroups(rows)
    expect(group.provider).toBe('deepseek')
    expect(group.model).toBe('d-v3')
    expect(group.status).toBe('502')
    expect(group.reqId).toBe('req_ff00')
  })
})

describe('downloadFilename', () => {
  it('stamps the export time', () => {
    expect(downloadFilename(new Date(2026, 9, 3, 7, 8, 9))).toBe(
      'nox9go-console-20261003-070809.log'
    )
  })
})