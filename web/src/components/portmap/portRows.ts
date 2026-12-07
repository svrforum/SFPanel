import type { PortMapRow } from '@/types/api'

export type ProtoFilter = 'all' | 'tcp' | 'udp'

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

/** The rows of the protocol that contain the query (trimmed, any case) in one
 * of their fields. An older node sends no addresses, so its rows are found by
 * everything else. */
export function filterPortRows(rows: PortMapRow[], query: string, proto: ProtoFilter): PortMapRow[] {
  const q = query.trim().toLowerCase()
  return rows.filter((r) =>
    (proto === 'all' || r.proto === proto) &&
    (!q || searchable(r).some((field) => field.toLowerCase().includes(q))),
  )
}

/** A rule is offered where something listens — what the old open-ports table
 * listed. A port Docker publishes with no listener ("bound") is the container
 * port rules tab's to govern. */
export function canAddRule(row: PortMapRow): boolean {
  return row.state === 'listening'
}

export type PortRisk = 'anywhere' | 'noRule' | null

const isLoopback = (address: string) => address === '::1' || address === 'localhost' || address.startsWith('127.')

/** What a row warns of. A container the firewall lets anyone reach, or a host
 * process listening with no rule over it — unless it listens on loopback
 * alone, which no rule is needed for: nothing off the host can reach it, and
 * it was marked in red with a rule offered. An older node sends no addresses,
 * and its rows are judged as before. */
export function portRisk(r: PortMapRow): PortRisk {
  const hasContainer = !!(r.containers && r.containers.length > 0)
  if (r.firewall && r.firewall.scope === 'Anywhere' && hasContainer) return 'anywhere'
  const localOnly = !!r.addresses && r.addresses.length > 0 && r.addresses.every(isLoopback)
  if (!r.firewall && !hasContainer && r.process && !localOnly) return 'noRule'
  return null
}
