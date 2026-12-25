import { describe, it, expect } from 'vitest'
import { raidTone } from './raid'

// mdadm --detail joins its state words with commas ("clean, degraded"), so a
// whole-string match left a broken array grey.
describe('raidTone', () => {
  it('reads each word of an mdadm state', () => {
    expect(['clean', 'active'].map(raidTone)).toEqual(['ok', 'ok'])
    expect(['clean, degraded', 'active, degraded, recovering', 'clean, resyncing'].map(raidTone)).toEqual(['warn', 'warn', 'warn'])
    expect(['clean, FAILED', 'inactive'].map(raidTone)).toEqual(['bad', 'bad'])
    expect(raidTone('')).toBe('other')
  })
})
