import type { ApiWarning } from '@/lib/warnings'

/** What the cluster page hands the page open in it. */
export interface ClusterOutletContext {
  /** Beside the heading, where the open page draws what can be done here (createPortal); null until it is there. */
  headSlot: HTMLElement | null
  /** The server took a leave or a disband: it restarts as a panel of its own. */
  exited: (how: 'left' | 'disbanded', warnings?: ApiWarning[]) => void
}
