import { describe, expect, it } from 'vitest'
import { isGroupOpen } from './menuGroups'

describe('a group of the menu', () => {
  it('is open while one of its pages is, until it is pressed', () => {
    expect([isGroupOpen({}, 'manage', false), isGroupOpen({}, 'manage', true)]).toEqual([false, true])
  })
  it('stays as a press left it, whatever page is open', () => {
    expect([isGroupOpen({ manage: true }, 'manage', false), isGroupOpen({ manage: false }, 'manage', true)]).toEqual([true, false])
    expect(isGroupOpen({ manage: true }, 'fleet', false)).toBe(false)
  })
})
