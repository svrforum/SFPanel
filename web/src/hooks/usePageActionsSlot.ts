import { createContext, useContext } from 'react'

/** The end of the head's first row, once it is drawn: PageHeader hands it out, PageActions draws into it. */
export interface PageActionsSlot {
  slot: HTMLElement | null
  setSlot: (slot: HTMLElement | null) => void
}

export const PageActionsSlotContext = createContext<PageActionsSlot>({ slot: null, setSlot: () => {} })

export function usePageActionsSlot(): PageActionsSlot {
  return useContext(PageActionsSlotContext)
}
