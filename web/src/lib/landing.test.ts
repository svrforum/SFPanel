import { describe, expect, it } from 'vitest'
import type { NavigateFunction } from 'react-router-dom'
import { finishSignIn, signInFrom } from './landing'

describe('where a sign-in leads', () => {
  const moves = (from?: string | null) => {
    const seen: unknown[][] = []
    finishSignIn(((...args: unknown[]) => { seen.push(args) }) as NavigateFunction, from)
    return seen
  }

  // The stop on the way is for the installed apps alone; what it does to them
  // is tried in e2e/tests/panel-bridge.spec.ts.
  it('is the first screen, by way of the dashboard, as one entry of the history', () => {
    expect(moves()).toEqual([['/dashboard'], ['/home', { replace: true }]])
  })

  it('is the address that asked for it, the same way', () => {
    expect(moves('/terminal?session=a1b2c3d4e5f6&node=n-2')).toEqual([['/dashboard'], ['/terminal?session=a1b2c3d4e5f6&node=n-2', { replace: true }]])
  })
})

describe('the address that asked for a sign-in', () => {
  it('is what the route guard passed on', () => {
    expect(signInFrom({ from: '/services?service=web.service' })).toBe('/services?service=web.service')
  })

  // Another site would be reached with a session just made: the router hands
  // an address of another origin to the browser.
  it('is never one that leaves the panel', () => {
    for (const from of ['//example.com/x', '/\\example.com', 'https://example.com', 'example.com', '', undefined, 7, { pathname: '/x' }]) {
      expect(signInFrom({ from }), String(from)).toBeNull()
    }
  })

  it('is none for a form opened on its own', () => {
    for (const state of [null, undefined, 'x', {}]) expect(signInFrom(state)).toBeNull()
  })
})
