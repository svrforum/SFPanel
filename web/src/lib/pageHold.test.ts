import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// A fresh module for each test: what is held is held by the module.
async function load() {
  vi.resetModules()
  return import('./pageHold')
}

/** Whether the browser would ask before the page is left. */
function asks() {
  const leaving = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(leaving)
  return leaving.defaultPrevented
}

beforeEach(() => { vi.stubGlobal('window', new EventTarget()) })
afterEach(() => { vi.unstubAllGlobals() })

describe('what holds the page', () => {
  it('is let go of once, by whoever took it, however often it is called', async () => {
    const { holdPage, isHeld } = await load()
    const first = holdPage('work')
    const second = holdPage('work')
    first()
    first()
    expect(isHeld()).toBe(true)
    second()
    expect(isHeld()).toBe(false)
  })

  it('makes the browser ask for a document, and for nothing else', async () => {
    const { holdPage, holdsText } = await load()
    const message = holdPage('message')
    const work = holdPage('work')
    expect(asks()).toBe(false)
    expect(holdsText()).toBe(true)
    message()
    expect(holdsText()).toBe(false)
    const edit = holdPage('edit')
    expect(asks()).toBe(true)
    expect(holdsText()).toBe(true)
    edit()
    expect(asks()).toBe(false)
    work()
  })

  it('is work until it has answered, also when the answer is a refusal', async () => {
    const { holding, isHeld } = await load()
    let refuse = () => {}
    const call = holding((name: string) => new Promise<string>((_, reject) => { refuse = () => reject(new Error(`no ${name}`)) }))
    const asked = call('disk')
    expect(isHeld()).toBe(true)
    refuse()
    await expect(asked).rejects.toThrow('no disk')
    expect(isHeld()).toBe(false)
  })

  it('tells who watches of every change', async () => {
    const { holdPage, onHoldChange, isHeld } = await load()
    const seen: boolean[] = []
    const stop = onHoldChange(() => seen.push(isHeld()))
    holdPage('edit')()
    stop()
    holdPage('edit')()
    expect(seen).toEqual([true, false])
  })
})

describe('drafts', () => {
  it('hold the page as long as there is one', async () => {
    const { createDrafts, isHeld } = await load()
    const drafts = createDrafts<string>()
    drafts.drop('never kept')
    expect(isHeld()).toBe(false)
    drafts.keep('a', 'one')
    drafts.keep('b', 'two')
    drafts.keep('a', 'one more')
    expect(drafts.read('a')).toBe('one more')
    drafts.drop('a')
    expect(asks()).toBe(true)
    drafts.drop('b')
    expect(isHeld()).toBe(false)
    drafts.keep('c', 'three')
    drafts.clear()
    expect(drafts.read('c')).toBeUndefined()
    expect(isHeld()).toBe(false)
  })
})
