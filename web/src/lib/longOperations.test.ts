import { describe, expect, it } from 'vitest'
import relaySource from '../../../internal/cluster/proxy_timeout.go?raw'
import apiSource from './api.ts?raw'

// Work that runs for minutes is waited for in two places: this page's own
// limit (LONG_OP_TIMEOUT in api.ts) and, for another server, the relay's
// (longProxyPaths in internal/cluster/proxy_timeout.go). The program doing the
// work is bound to the request, so the shorter of the two ends it part of the
// way through. A route in one list and not in the other is that fault.

interface Call { path: string; method: string; long: boolean }

/** Every request(…) in api.ts: its path with ${…} as "x", its method, and whether it waits for minutes. */
function calls(source: string): Call[] {
  const found: Call[] = []
  for (const at of source.matchAll(/this\.request(?:<|\()/g)) {
    // Past the type argument, if there is one, to the call's own parenthesis.
    let i = at.index + 'this.request'.length
    if (source[i] === '<') {
      let depth = 0
      for (; i < source.length; i++) {
        if (source[i] === '<') depth++
        else if (source[i] === '>' && source[i - 1] !== '=' && --depth === 0) { i++; break }
      }
    }
    if (source[i] !== '(') continue
    let depth = 0
    let end = i
    for (; end < source.length; end++) {
      if (source[end] === '(') depth++
      else if (source[end] === ')' && --depth === 0) break
    }
    const args = source.slice(i + 1, end)
    const path = args.match(/^\s*(?:'([^']*)'|`((?:[^`\\$]|\$\{(?:[^{}]|\{[^}]*\})*\}|\$)*)`)/)
    if (!path) continue
    found.push({
      path: (path[1] ?? path[0].trim().slice(1, -1)).replace(/\$\{(?:[^{}]|\{[^}]*\})*\}/g, 'x'),
      method: args.match(/method:\s*'([A-Z]+)'/)?.[1] ?? 'GET',
      long: args.includes('LONG_OP_TIMEOUT'),
    })
  }
  return found
}

const api = calls(apiSource)
const goList = (name: string) => [...relaySource
  .match(new RegExp(`var ${name} = \\[\\]string\\{([\\s\\S]*?)\\n\\}`))![1]
  .matchAll(/^\t"([^"]+)"/gm)].map((m) => m[1])
const always = goList('longProxyPaths')
const writes = goList('longProxyWrites')

const relayed = ({ path, method }: Call) =>
  always.some((p) => `/api/v1${path}`.includes(p)) ||
  (method !== 'GET' && writes.some((p) => `/api/v1${path}`.split('?')[0].includes(p)))

describe('operations that take minutes', () => {
  it('reads both lists', () => {
    expect(api.length).toBeGreaterThan(200)
    expect(api.filter((c) => c.long).length).toBeGreaterThan(30)
    expect(always.length).toBeGreaterThan(30)
    expect(writes.length).toBeGreaterThan(4)
  })

  it('waits for them on another server too', () => {
    expect(api.filter((c) => c.long && !relayed(c)).map((c) => `${c.method} ${c.path}`)).toEqual([])
  })

  it('waits for them on the page too', () => {
    // Paths the relay's lists cover although nothing slow happens there: they
    // write a file, change one setting, or only look.
    const quick = [
      /^(PUT|DELETE) \/docker\/compose\/x(\/env|\/healthcheck\/x)?$/, /^POST \/docker\/compose\/(import|x\/(diff|validate|healthcheck\/x\/test))$/,
      /^(PUT|DELETE) \/cron\//, /^PUT \/swap\/swappiness$/, /^POST \/docker\/containers\/x\/(start|pause|unpause)$/,
      /^(POST|DELETE|PUT) \/files\/(mkdir|write|rename|trash|touch|link)/, /^DELETE \/disks\/x\/partitions\/x$/,
    ]
    // Two minutes of its own: it adds up every volume the stack would move.
    const ownLimit = /^POST \/docker\/compose\/x\/migrate\/preflight/
    expect(api.filter((c) => c.method !== 'GET' && !c.long && relayed(c)).map((c) => `${c.method} ${c.path}`)
      .filter((c) => !ownLimit.test(c) && !quick.some((q) => q.test(c)))).toEqual([])
  })
})
