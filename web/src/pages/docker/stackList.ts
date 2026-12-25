import type { ComposeProjectWithStatus, ImageUpdateStatus } from '@/types/api'
import { containerProblem, stackInPart, type RunningStack } from '@/lib/running'

/** Services running out of those there are, or a dash where Docker could not be asked: "0/0" says stopped. */
export function stackTally(p: Pick<ComposeProjectWithStatus, 'real_status' | 'running_count' | 'service_count'>): string {
  return p.real_status === 'unknown' ? '—' : `${p.running_count}/${p.service_count}`
}

export const stackNeedsLook = (stack: RunningStack) => stackInPart(stack) || stack.containers.some((c) => containerProblem(c) !== null)

/**
 * How many of the stack's images have a newer one. A container that Docker
 * lists by its image's id runs what its name no longer means: the newer image
 * is on the server already. A stack started outside the panel has none to
 * offer, because it has no update there either.
 */
export function newImages(stack: RunningStack, updates: ImageUpdateStatus[] | null): number {
  if (!updates || !stack.managed) return 0
  const newer = new Set(updates.filter((u) => u.has_update).map((u) => u.image))
  return new Set(stack.containers.map((c) => c.image).filter((image) => newer.has(image) || image.startsWith('sha256:'))).size
}

/** What is wrong first, then what has a new image, then what runs, then what is stopped; by name, as they came, within each. */
export function gridOrder(stacks: RunningStack[], updates: ImageUpdateStatus[] | null): RunningStack[] {
  const rank = (s: RunningStack) => (stackNeedsLook(s) ? 0 : newImages(s, updates) > 0 ? 1 : s.state === 'stopped' ? 3 : 2)
  return [...stacks].sort((a, b) => rank(a) - rank(b))
}

/** How many lines differ between two texts, as an edit of so many lines. */
export function changedLines(before: string, after: string): number {
  if (before === after) return 0
  const left = new Map<string, number>()
  for (const line of before.split('\n')) left.set(line, (left.get(line) ?? 0) + 1)
  let added = 0
  for (const line of after.split('\n')) {
    const seen = left.get(line) ?? 0
    if (seen > 0) left.set(line, seen - 1)
    else added++
  }
  const removed = [...left.values()].reduce((sum, n) => sum + n, 0)
  return Math.max(added, removed, 1)
}
