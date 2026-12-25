import { useState, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import type { ApiError } from '@/lib/api'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@/components/ui/dialog'

/** Which way in would close: "22", "3628" or both, as the refusal names them. */
function accessText(ports: string, panelPort: string | undefined) {
  const closed = ports.split(', ')
  if (panelPort === undefined || !closed.includes(panelPort)) return 'firewall.rules.lockoutBodySsh'
  return closed.length > 1 ? 'firewall.rules.lockoutBodyBoth' : 'firewall.rules.lockoutBodyPanel'
}

/**
 * The lockout guard's force-override prompt, shared by every page that changes
 * ufw rules: the rules page and the listening-ports page send the same request
 * and get the same 409 UFW_LOCKOUT, and both offer to go ahead with ?force=true.
 *
 * With `allow`, a refusal that names the ports it wants open offers to allow
 * them and go on, which is what the operator meant.
 *
 * handleLockoutError returns true if it consumed a lockout refusal by opening
 * the prompt; callers toast only when it is false. Only the lockout guard can
 * be overridden: a Proxmox host's refusal is also a 409, and forcing it would
 * get the same answer. A refusal naming 8006 is about the Proxmox web UI, and
 * one with cluster_ports about the ports the other nodes reach this one on —
 * not SSH or the panel, which is what the code alone is worded as.
 */
export function useLockoutGuard() {
  const { t } = useTranslation()
  // The refusal outlives `open`, so the closing animation shows it rather
  // than the standalone title over an empty body.
  const [lockout, setLockout] = useState<{ message: string; cluster: boolean; busy: boolean; retry: () => Promise<void>; allow?: () => Promise<void> } | null>(null)
  const [open, setOpen] = useState(false)

  const handleLockoutError = useCallback((err: unknown, retry: () => Promise<void>, allow?: (ports: string[]) => Promise<void>): boolean => {
    const e = err as ApiError
    if (e?.status === 409 && (!e.code || e.code === 'UFW_LOCKOUT')) {
      const message = e.details?.cluster_ports
        // "3629, 3630": a denied port names one, enabling every one left closed.
        ? t('firewall.rules.lockoutBodyCluster', { cluster_ports: e.details.cluster_ports, count: e.details.cluster_ports.split(',').length })
        : e.details?.port === '8006' ? t('firewall.rules.lockoutBodyPve')
          : e.details?.access_ports ? t(accessText(e.details.access_ports, e.details.panel_port), { port: e.details.panel_port }) : e.message
      // Every port that is needed, not only those this refusal is about: an
      // older server does not name them, and then there is nothing to offer.
      const needed = e.details?.ports?.split(', ')
      setLockout({ message, cluster: !!e.details?.cluster_ports, busy: false, retry, allow: allow && needed ? () => allow(needed) : undefined })
      setOpen(true)
      return true
    }
    return false
  }, [t])

  const clearLockout = useCallback(() => setOpen(false), [])

  const run = async (go?: () => Promise<void>) => {
    if (!open || !go) return
    setLockout((l) => (l ? { ...l, busy: true } : l))
    try {
      await go()
    } finally {
      setLockout((l) => (l ? { ...l, busy: false } : l))
    }
  }

  const lockoutDialog = (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="text-destructive">
            {lockout?.cluster ? t('firewall.lockout.titleCluster') : t('firewall.lockout.title')}
          </DialogTitle>
          {/* A cluster port lockout leaves the operator's own access alone, so
              the generic "only if you can still reach this server" test would
              pass while the node drops out; its body already says "only if
              you are sure". */}
          <DialogDescription className="whitespace-pre-line">
            {lockout?.message}
            {!lockout?.cluster && <>{'\n\n'}{t('firewall.lockout.warning')}</>}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="gap-2">
          <Button variant="outline" onClick={() => setOpen(false)}>
            {t('common.cancel')}
          </Button>
          <Button loading={lockout?.busy} variant={lockout?.allow ? 'outline' : 'destructive'} disabled={lockout?.busy} onClick={() => void run(lockout?.retry)}>
            {t('firewall.lockout.proceed')}
          </Button>
          {lockout?.allow && (
            <Button loading={lockout.busy} disabled={lockout.busy} onClick={() => void run(lockout.allow)}>{t('firewall.lockout.allow')}</Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )

  return { handleLockoutError, clearLockout, lockoutDialog }
}
