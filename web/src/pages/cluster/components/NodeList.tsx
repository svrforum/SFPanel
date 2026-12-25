import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { Loader2 } from 'lucide-react'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { hrefWithNode } from '@/lib/serverScope'
import { KindBadge } from './KindBadge'
import { LastAnswer, NodeLabels, NodeRow, NodeStatus, NodeVersion, type NodeLine } from './NodeCard'

/** A server that is between two roles and in no list for the moment. */
export interface AbsentNode { id: string; name: string; text: string }

/** The cluster's servers: one line each, a table where there is room for its columns. */
export function NodeList({ lines, absent, versionsKnown }: {
  lines: NodeLine[]
  absent: AbsentNode[]
  /** Until the versions have been read, a missing one is not said to be missing. */
  versionsKnown: boolean
}) {
  const { t } = useTranslation()
  return (
    <>
      <div className="hidden overflow-hidden rounded-2xl bg-card md:block">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('cluster.nodes.name')}</TableHead>
              <TableHead>{t('cluster.nodes.kind')}</TableHead>
              <TableHead>{t('common.status')}</TableHead>
              <TableHead>{t('cluster.nodes.version')}</TableHead>
              <TableHead className="max-lg:hidden">{t('cluster.nodes.address')}</TableHead>
              <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {lines.map(({ node, kind, status, attached, version, reference, behind, step, menu }) => (
              <TableRow key={node.id}>
                <TableCell className="whitespace-normal">
                  <div className="flex flex-wrap items-center gap-x-2">
                    <Link
                      to={hrefWithNode('/dashboard', node.id)}
                      data-node-name
                      className="wrap-anywhere rounded-sm text-body font-semibold underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      {node.name}
                    </Link>
                    {attached && <span className="text-caption text-muted-foreground">({t('layout.cluster.localNode')})</span>}
                  </div>
                  <NodeLabels node={node} />
                </TableCell>
                <TableCell><KindBadge kind={kind} /></TableCell>
                <TableCell>
                  <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                    <NodeStatus status={status} />
                    {status === 'offline' && <span className="text-caption text-destructive"><LastAnswer node={node} /></span>}
                  </span>
                </TableCell>
                <TableCell className="whitespace-normal text-body">
                  {version || step
                    ? <NodeVersion version={version} reference={reference} behind={behind} step={step} />
                    : versionsKnown && <span className="text-muted-foreground">—</span>}
                </TableCell>
                <TableCell className="text-body tabular-nums text-muted-foreground max-lg:hidden">{node.api_address}</TableCell>
                <TableCell className="text-right">{menu}</TableCell>
              </TableRow>
            ))}
            {absent.map(({ id, name, text }) => (
              <TableRow key={`absent-${id}`}>
                <TableCell><span data-node-name className="text-body font-semibold">{name}</span></TableCell>
                <TableCell colSpan={5} className="text-body text-muted-foreground">
                  <span className="inline-flex items-center gap-2"><Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden />{text}</span>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>

      <div className="divide-y divide-border rounded-2xl bg-card md:hidden">
        {lines.map((line) => <NodeRow key={line.node.id} {...line} />)}
        {absent.map(({ id, name, text }) => (
          <div key={`absent-${id}`} className="px-4 py-3">
            <p className="text-body font-semibold">{name}</p>
            <p className="mt-0.5 inline-flex items-center gap-2 text-caption text-muted-foreground">
              <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden />{text}
            </p>
          </div>
        ))}
      </div>
    </>
  )
}
