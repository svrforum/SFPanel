import type { ApiWarning } from '@/lib/warnings'

/** What the cluster page hands the page open in it. */
export interface ClusterOutletContext {
  /** The server took a leave or a disband: it restarts as a panel of its own. */
  exited: (how: 'left' | 'disbanded', warnings?: ApiWarning[]) => void
}
