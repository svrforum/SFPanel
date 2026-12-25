import { exposure } from '@/lib/netmap'
import type { PortMapRow } from '@/types/api'

// What a search matches on one row: the port, the protocol, the listening
// process and its PID, every address, and each container with its stack.
function searchable(r: PortMapRow): string[] {
  return [
    String(r.port),
    r.proto,
    r.process?.name ?? '',
    r.process && r.process.pid > 0 ? String(r.process.pid) : '',
    ...(r.addresses ?? []),
    ...(r.containers ?? []).flatMap((c) => [c.name, c.stack]),
  ]
}

/** The rows that contain the query (trimmed, any case) in one of their fields. */
export function filterPortRows(rows: PortMapRow[], query: string): PortMapRow[] {
  const q = query.trim().toLowerCase()
  return q ? rows.filter((r) => searchable(r).some((field) => field.toLowerCase().includes(q))) : rows
}

export type Reach = NonNullable<PortMapRow['reach']>

/** Who can connect, as the server judged it. One older than that is known only to keep a loopback port to itself. */
export function reachOf(r: PortMapRow): Reach {
  return r.reach ?? (exposure(r.addresses).kind === 'local' ? 'local' : 'unknown')
}

export const isContainerPort = (r: PortMapRow) => (r.containers ?? []).length > 0

/** The ports something else can reach, those that are closed, and the server's own. */
export function portGroups(rows: PortMapRow[]): { open: PortMapRow[]; blocked: PortMapRow[]; local: PortMapRow[] } {
  const sorted = [...rows].sort((a, b) => a.port - b.port || a.proto.localeCompare(b.proto))
  return {
    open: sorted.filter((r) => !['blocked', 'local'].includes(reachOf(r))),
    blocked: sorted.filter((r) => reachOf(r) === 'blocked'),
    local: sorted.filter((r) => reachOf(r) === 'local'),
  }
}
