import { api } from '@/lib/api'
import { linkHost } from '@/lib/running'
import { useServerScope } from '@/hooks/useServerScope'

/** The host name this browser reaches the panel by: the desktop app's server, or the page's own. */
export function browserHost(): string {
  if (api.serverUrl) {
    try {
      return new URL(api.serverUrl).hostname
    } catch {
      // A malformed saved address: the page's own host is the better guess.
    }
  }
  return window.location.hostname
}

/** The host the ports of the server the page is on are opened at; null when it is not known. */
export function usePortHost(): string | null {
  const { selected, localId, current } = useServerScope()
  return linkHost(!selected || selected === localId, current?.api_address, browserHost())
}
