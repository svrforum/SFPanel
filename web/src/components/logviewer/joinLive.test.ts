import { expect, it } from 'vitest'
import { joinLive } from './logViewUtils'

// The stream opens, then the file is read: lines written in between are in both.
it('shows the lines a read and the stream have in common once', () => {
  expect(joinLive(['a', 'b', 'c'], ['b', 'c', 'd'])).toEqual(['a', 'b', 'c', 'd'])
  expect(joinLive(['a', 'b'], ['c'])).toEqual(['a', 'b', 'c'])
  expect(joinLive(['a', 'x', 'x'], ['x', 'x', 'x'])).toEqual(['a', 'x', 'x', 'x'])
  expect(joinLive([], ['a'])).toEqual(['a'])
  expect(joinLive(['a'], [])).toEqual(['a'])
})
