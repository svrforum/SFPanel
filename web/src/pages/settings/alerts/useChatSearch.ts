import { useCallback, useEffect, useState } from 'react'
import { api } from '@/lib/api'
import type { TelegramChats } from '@/types/api'

const LOOK_EVERY = 3_000
/** Two minutes of looking. */
const LOOKS = 40

type Chats = TelegramChats['chats']

/**
 * Looks for the chat the bot is written to while the operator is over in
 * Telegram: every few seconds, and at once when this page is seen again, so
 * that nothing need be pressed here. It stops at the first chats, at the
 * first refusal and after two minutes (tired).
 */
export function useChatSearch({ token, looking, onFound, onRefused }: {
  /** '' is the saved one. */
  token: string
  looking: boolean
  /** Both must stay the same function between renders. */
  onFound: (chats: Chats) => void
  onRefused: (err: unknown) => void
}): { tired: boolean; again: () => void } {
  const [round, setRound] = useState(0)
  const [tiredOf, setTiredOf] = useState(-1)

  useEffect(() => {
    if (!looking) return
    let over = false
    let asking = false
    let left = LOOKS
    let timer = 0

    const look = async () => {
      window.clearTimeout(timer)
      if (over || asking || document.visibilityState !== 'visible') return
      asking = true
      try {
        const { chats } = await api.findTelegramChats(token)
        if (over) return
        if (chats.length > 0) {
          over = true
          onFound(chats)
          return
        }
      } catch (err) {
        if (over) return
        over = true
        onRefused(err)
        return
      } finally {
        asking = false
      }
      left -= 1
      if (left > 0) timer = window.setTimeout(look, LOOK_EVERY)
      else setTiredOf(round)
    }

    timer = window.setTimeout(look, round === 0 ? LOOK_EVERY : 0)
    document.addEventListener('visibilitychange', look)
    return () => {
      over = true
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', look)
    }
  }, [looking, token, round, onFound, onRefused])

  const again = useCallback(() => setRound((n) => n + 1), [])
  return { tired: tiredOf === round, again }
}
