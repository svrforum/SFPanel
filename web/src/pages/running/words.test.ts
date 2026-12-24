import { describe, expect, it } from 'vitest'
import type { TFunction } from 'i18next'
import type { Container } from '@/types/api'
import { nodeContents } from '@/lib/running'
import { containerWord, serviceNote } from './words'

const t = ((key: string, values?: object) => (values ? `${key} ${JSON.stringify(values)}` : key)) as unknown as TFunction
const container = (State: string, Status: string, extra: Partial<Container> = {}) => nodeContents([], [
  { Id: 'web', Names: ['/web'], Image: 'web:latest', State, Status, Ports: [], Created: 0, Labels: {}, ...extra },
], null).standalone[0]

describe('a container that could not be started', () => {
  // Docker's words for it are of the run before, which may have ended well and
  // weeks ago, and it gives the code of the failed start with them.
  it.each([['created', 'Created'], ['exited', 'Exited (128) 7 days ago']])('says so and nothing of when it ended: %s', (state, status) => {
    const c = container(state, status, { start_failed: true })
    expect(containerWord(c, t)).toEqual({ text: 'running.state.startFailed', tone: 'destructive' })
    expect(serviceNote(c, t, 'en')).toBe('running.state.startFailed')
  })

  it('is told from one nobody has started and from one that ended', () => {
    expect(containerWord(container('created', 'Created'), t)).toEqual({ text: 'running.state.created', tone: 'muted' })
    expect(serviceNote(container('exited', 'Exited (1) 7 days ago'), t, 'en')).toBe('running.exitedCode {"ago":"7 days ago","code":1}')
  })
})
