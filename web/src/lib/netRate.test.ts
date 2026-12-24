import { describe, expect, it } from 'vitest'
import type { Metrics } from '@/types/api'
import { netRate } from './netRate'

const at = (seconds: number, sent: number, recv: number) => ({ timestamp: 1_000_000 + seconds * 1000, net_bytes_sent: sent, net_bytes_recv: recv }) as Metrics

describe('the network speed between two samples', () => {
  it('is bytes a second', () => {
    expect(netRate(at(0, 1000, 5000), at(2, 3000, 5500))).toEqual({ sent: 1000, recv: 250 })
  })

  // Read as a speed, the bytes of a minute without a connection were drawn
  // as those of the last two seconds.
  it('is not known from the first sample, over a gap, or when the counters started over', () => {
    expect(netRate(null, at(0, 1000, 1000))).toBeNull()
    expect(netRate(at(0, 0, 0), at(16, 9000, 9000))).toBeNull()
    expect(netRate(at(0, 9000, 9000), at(2, 100, 9100))).toBeNull()
    expect(netRate(at(0, 9000, 9000), at(2, 9100, 100))).toBeNull()
    // The same sample again: no time has passed.
    expect(netRate(at(0, 1000, 1000), at(0, 1000, 1000))).toBeNull()
  })
})
