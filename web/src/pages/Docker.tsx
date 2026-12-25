import { useCallback, useEffect, useState } from 'react'
import { Outlet, useOutletContext } from 'react-router-dom'
import { OutputDialog, useSSEOutput } from '@/components/OutputDialog'
import { DockerStatusCard } from '@/pages/packages/components/DockerStatusCard'
import { api } from '@/lib/api'
import type { DockerStatus } from '@/types/api'

// The strip's open tab, which takes the focus when the output dialog closes
// over a card that went with the install (and its button with it).
const openTab = () => document.querySelector<HTMLElement>('#main-content header [aria-current="page"]')

/**
 * What Docker's pages and the app store share. The app store reads the
 * overview the shell already fetched from the shell's context, so the context
 * is handed on.
 *
 * A server where Docker is not installed gets the Docker card
 * above the page, to install it in place. The status is read
 * alongside the page, which does not wait for it; a Docker that is installed
 * but stopped gets no card, only each page's own error. Once the card reports
 * Docker installed it goes, and the page is mounted again so it reads again.
 * Switching servers remounts this layout, which reads the new server's
 * status.
 */
export default function Docker() {
  const output = useSSEOutput()
  const [docker, setDocker] = useState<DockerStatus | null>(null)
  const [reads, setReads] = useState(0)

  useEffect(() => {
    let current = true
    // A failed read draws no card: the pages say what is wrong.
    api.getDockerStatus().then((status) => { if (current) setDocker(status) }).catch(() => {})
    return () => { current = false }
  }, [])

  const missing = docker?.installed === false
  const onStatus = useCallback((status: DockerStatus) => {
    setDocker(status)
    if (status.installed && missing) setReads((n) => n + 1)
  }, [missing])
  // Also where Docker is there and its forwarding policy cuts a Proxmox host's guests off.
  const card = docker && (!docker.installed || (docker.proxmox_host && docker.forward_policy === 'DROP'))

  return (
    <div className="space-y-4">
      {card && <DockerStatusCard output={output} onStatus={onStatus} />}

      <div key={reads}>
        <Outlet context={useOutletContext()} />
      </div>

      <OutputDialog state={output.state} onClose={output.closeOutput} returnFocus={openTab} />
    </div>
  )
}
