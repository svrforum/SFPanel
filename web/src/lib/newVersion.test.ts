import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// The browser as far as the watch looks at it. An event on `page` stands for
// one on a field in it: what the field is, the test says.
const reload = vi.fn()
let page: EventTarget & { hidden: boolean; matches: (s: string) => boolean; closest: () => null }
let field: 'form' | 'search'
let worker: EventTarget & { controller: unknown; ready: Promise<never> }
let store: Map<string, string>

async function watch({ worker: had = true } = {}) {
  worker.controller = had ? {} : null
  vi.resetModules()
  const version = await import('./newVersion')
  const hold = await import('./pageHold')
  version.watchForNewVersion()
  return { ...version, ...hold }
}

const deployed = () => worker.dispatchEvent(new Event('controllerchange'))
const look = (away: boolean) => { page.hidden = away; page.dispatchEvent(new Event('visibilitychange')) }
const type = (into: 'form' | 'search') => { field = into; page.dispatchEvent(new Event('input')) }

beforeEach(() => {
  reload.mockReset()
  field = 'form'
  store = new Map()
  page = Object.assign(new EventTarget(), {
    hidden: false,
    // The selector leaves a search out.
    matches: (selector: string) => { expect(selector).toContain('input:not([type="search"])'); return field === 'form' },
    closest: () => null,
  })
  worker = Object.assign(new EventTarget(), { controller: {}, ready: new Promise<never>(() => {}) })
  vi.stubGlobal('window', Object.assign(new EventTarget(), { location: { reload } }))
  vi.stubGlobal('document', page)
  vi.stubGlobal('navigator', { serviceWorker: worker })
  vi.stubGlobal('sessionStorage', { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => { store.set(k, v) } })
})
afterEach(() => { vi.unstubAllGlobals() })

describe('the new version of a panel in an open tab', () => {
  it('waits for the next section while somebody looks', async () => {
    const { sectionOpened } = await watch()
    sectionOpened()
    expect(reload).not.toHaveBeenCalled()
    deployed()
    expect(reload).not.toHaveBeenCalled()
    sectionOpened()
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('is loaded when the tab is left', async () => {
    await watch()
    deployed()
    look(true)
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('is loaded at once in a tab nobody looks at', async () => {
    await watch()
    page.hidden = true
    deployed()
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('is not the first one: a page without a worker is that version already', async () => {
    const { sectionOpened } = await watch({ worker: false })
    deployed()
    look(true)
    sectionOpened()
    expect(reload).not.toHaveBeenCalled()
  })

  it('does not take a form away from under somebody who looked away', async () => {
    const { sectionOpened } = await watch()
    deployed()
    type('form')
    look(true)
    expect(reload).not.toHaveBeenCalled()
    look(false)
    sectionOpened()
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('does not count a search as a form', async () => {
    await watch()
    deployed()
    type('search')
    look(true)
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('waits for text that is held, and says so', async () => {
    const { sectionOpened, holdPage, newVersionHeldBack, onNewVersionHeldBack } = await watch()
    const told = vi.fn()
    onNewVersionHeldBack(told)
    const letGo = holdPage('edit')
    expect(newVersionHeldBack()).toBe(false)
    told.mockReset()
    deployed()
    expect(told).toHaveBeenCalled()
    expect(newVersionHeldBack()).toBe(true)
    sectionOpened()
    look(true)
    look(false)
    expect(reload).not.toHaveBeenCalled()
    letGo()
    expect(newVersionHeldBack()).toBe(false)
    // Saved in front of the operator: not pulled from under them.
    expect(reload).not.toHaveBeenCalled()
    sectionOpened()
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('waits for work it would cut short, without a word, and comes when that ends unseen', async () => {
    const { holdPage, newVersionHeldBack } = await watch()
    const done = holdPage('work')
    deployed()
    expect(newVersionHeldBack()).toBe(false)
    look(true)
    expect(reload).not.toHaveBeenCalled()
    done()
    expect(reload).toHaveBeenCalledTimes(1)
  })
})

describe('a part of the page that is gone from the server', () => {
  const missing = () => {
    const e = new Event('vite:preloadError', { cancelable: true })
    window.dispatchEvent(e)
    return e.defaultPrevented
  }

  it('loads the page again, once in ten seconds', async () => {
    await watch()
    expect(missing()).toBe(true)
    // The error goes on to the page the second time: it is really missing.
    expect(missing()).toBe(false)
    expect(reload).toHaveBeenCalledTimes(1)
    store.set('sfpanel:chunk-reload-at', String(Date.now() - 11_000))
    expect(missing()).toBe(true)
    expect(reload).toHaveBeenCalledTimes(2)
  })

  it('does not while something is held', async () => {
    const { holdPage } = await watch()
    const letGo = holdPage('edit')
    expect(missing()).toBe(false)
    expect(reload).not.toHaveBeenCalled()
    letGo()
    expect(missing()).toBe(true)
  })
})
