import { describe, expect, it } from 'vitest'
import type { PortMapRow } from '@/types/api'
import { filterPortRows, portGroups, reachOf } from './portRows'

const row = (o: Partial<PortMapRow> & { port: number }): PortMapRow => ({ proto: 'tcp', state: 'listening', firewall: null, containers: [], process: null, ...o })
const ROWS = [
  row({ port: 22, process: { pid: 812, name: 'sshd' }, addresses: ['0.0.0.0', '::'] }),
  row({ port: 53, proto: 'udp', process: { pid: 640, name: 'resolver' } }),           // an older node: no addresses
  row({ port: 8080, state: 'bound', containers: [{ id: 'c1', name: 'web', stack: 'site' }], addresses: ['0.0.0.0'] }),
]

describe('filterPortRows', () => {
  it('finds a row by port, protocol, process, pid, address, container and stack', () => {
    const found = (q: string) => filterPortRows(ROWS, q).map((r) => r.port)
    expect(found(' SSHD ')).toEqual([22])
    expect(found('640')).toEqual([53])
    expect(found('udp')).toEqual([53])
    expect(found('::')).toEqual([22])
    expect(found('site')).toEqual([8080])
    // One without addresses, from an older server, is found by its port and not by an address.
    expect(found('53')).toEqual([53])
    expect(found('0.0.0.0')).toEqual([22, 8080])
    expect(found('')).toHaveLength(3)
  })
})

describe('who can connect', () => {
  it('is what the server says, and of an older one only that loopback is its own', () => {
    expect(reachOf(row({ port: 1, reach: 'blocked', addresses: ['127.0.0.1'] }))).toBe('blocked')
    expect(reachOf(row({ port: 1, addresses: ['127.0.0.53', '::1'] }))).toBe('local')
    expect(reachOf(row({ port: 1, addresses: ['0.0.0.0'] }))).toBe('unknown')
  })

  it('puts the ports that can be reached first, by number', () => {
    const g = portGroups([
      row({ port: 90, reach: 'anyone' }), row({ port: 80, reach: 'only' }), row({ port: 70, reach: 'blocked' }), row({ port: 60, reach: 'local' }), row({ port: 85, reach: 'unknown' }),
    ])
    expect([g.open, g.blocked, g.local].map((l) => l.map((r) => r.port))).toEqual([[80, 85, 90], [70], [60]])
  })
})
