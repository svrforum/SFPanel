import { useEffect, useMemo, useState } from 'react'
import { api } from '@/lib/api'
import { freeArrays, freeDevices, freeVolumes } from './freeDevices'
import type { BlockDevice, LogicalVolume } from '@/types/api'

// useFreeDevices loads the host's disks while a dialog that picks one is open,
// and the devices among them that can be taken (see freeDevices). failed says
// the list could not be read, which is not the same as there being none.
// arrays adds the md arrays nothing is on (see freeArrays): for a file system,
// a physical volume or swap, not for building another array. volumes adds the
// logical volumes a file system can go on (see freeVolumes).
export function useFreeDevices(open: boolean, { arrays = false, volumes = false }: { arrays?: boolean; volumes?: boolean } = {}) {
  const [disks, setDisks] = useState<BlockDevice[]>([])
  const [lvs, setLvs] = useState<LogicalVolume[]>([])
  const [loading, setLoading] = useState(open)
  const [failed, setFailed] = useState(false)

  // Each opening starts over (adjust-state-during-render, as in
  // TypeToConfirmDialog).
  const [prevOpen, setPrevOpen] = useState(open)
  if (prevOpen !== open) {
    setPrevOpen(open)
    if (open) {
      setLoading(true)
      setFailed(false)
    }
  }

  useEffect(() => {
    if (!open) return
    let cancelled = false
    // No LVM on the host is an error from that list, and no volumes here.
    Promise.all([api.getDiskOverview(), volumes ? api.getLVMLVs().then((r) => r.items).catch(() => []) : []])
      .then(([data, found]) => {
        if (cancelled) return
        setDisks(data || [])
        setLvs(found)
      })
      .catch(() => {
        if (cancelled) return
        setDisks([])
        setFailed(true)
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => { cancelled = true }
  }, [open, volumes])

  const free = useMemo(() => [...freeDevices(disks), ...(arrays ? freeArrays(disks) : []), ...(volumes ? freeVolumes(disks, lvs) : [])], [disks, lvs, arrays, volumes])
  return { disks, free, loading, failed }
}
