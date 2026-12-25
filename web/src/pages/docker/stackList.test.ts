import { describe, expect, it } from 'vitest'
import type { ComposeProjectWithStatus, Container, ImageUpdateStatus } from '@/types/api'
import { filterContents, nodeContents, PROJECT_LABEL } from '@/lib/running'
import { changedLines, gridOrder, newImages, stackTally } from './stackList'

const project = (name: string) => ({ name, path: `/opt/stacks/${name}`, compose_file: 'compose.yaml', has_env: false, service_count: 0, running_count: 0, real_status: 'running' }) as ComposeProjectWithStatus
const container = (stack: string, over: Partial<Container> = {}): Container => ({
  Id: `${stack}-id`, Names: [`/${stack}-app-1`], Image: `${stack}:1`, State: 'running', Status: 'Up 2 hours', Ports: [], Created: 0, Labels: { [PROJECT_LABEL]: stack }, ...over,
})
const newer = (image: string): ImageUpdateStatus => ({ image, current_id: '', has_update: true })

const contents = nodeContents(['calm', 'down', 'fresh', 'off'].map(project), [
  container('calm', { Ports: [{ PrivatePort: 80, PublicPort: 8096, Type: 'tcp' }] }),
  container('down', { State: 'exited', Status: 'Exited (1) 2 hours ago' }),
  container('fresh'),
  container('off', { State: 'exited', Status: 'Exited (0) 2 hours ago' }),
  container('stranger'),
], 'host')
const names = (list: { name: string }[]) => list.map((s) => s.name)

describe('the stacks of a server', () => {
  it('stand with what is wrong first and what is stopped last', () => {
    expect(names(gridOrder(contents.stacks, null))).toEqual(['down', 'calm', 'fresh', 'stranger', 'off'])
  })
  it('with a new image come right after what is wrong', () => {
    expect(names(gridOrder(contents.stacks, [newer('fresh:1')]))).toEqual(['down', 'fresh', 'calm', 'stranger', 'off'])
  })
  it('are found by a port, the one on the server or the one inside', () => {
    expect(names(filterContents(contents, '8096').stacks)).toEqual(['calm'])
    expect(names(filterContents(contents, '80').stacks)).toEqual(['calm'])
    expect(names(filterContents(contents, '96').stacks)).toEqual([])
  })
})

describe('new images', () => {
  const stack = (name: string, over: Partial<Container> = {}) => nodeContents(name === 'stranger' ? [] : [project(name)], [container(name, over)], null).stacks[0]
  it('are none before anybody asked', () => {
    expect(newImages(stack('a', { Image: 'sha256:abc' }), null)).toBe(0)
  })
  it('count an image the server has already but the container does not run', () => {
    expect(newImages(stack('a', { Image: 'sha256:abc' }), [])).toBe(1)
  })
  it('are not offered to a stack the panel cannot update', () => {
    expect(newImages(stack('stranger'), [newer('stranger:1')])).toBe(0)
  })
})

describe('changed lines', () => {
  it('count an edited line once', () => {
    expect(changedLines('A=1\nB=2', 'A=1\nB=3')).toBe(1)
    expect(changedLines('A=1', 'A=1\nB=3\nC=4')).toBe(2)
    expect(changedLines('A=1', 'A=1')).toBe(0)
  })
  it('never say none of a file that differs', () => {
    expect(changedLines('A=1\nB=2', 'B=2\nA=1')).toBe(1)
  })
})

it('a stack Docker could not be asked about has no count', () => {
  expect(stackTally({ real_status: 'unknown', running_count: 0, service_count: 0 })).toBe('—')
  expect(stackTally({ real_status: 'partial', running_count: 1, service_count: 3 })).toBe('1/3')
})
