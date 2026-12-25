import type { NavGroup } from '@/lib/navigation'

/** The groups the menu folds, each behind a row of its own. */
export type MenuGroup = Extract<NavGroup, 'manage' | 'fleet'>
/** What a press left of each: open or closed; absent for one never pressed. */
export type MenuGroups = Partial<Record<MenuGroup, boolean>>

const KEY = 'sfpanel-menu-groups'

export function readMenuGroups(): MenuGroups {
  try {
    const kept = JSON.parse(localStorage.getItem(KEY) ?? '{}') as Record<string, unknown> | null
    return Object.fromEntries(Object.entries(kept ?? {}).filter(([, open]) => typeof open === 'boolean'))
  } catch {
    return {}
  }
}

export function keepMenuGroups(groups: MenuGroups): void {
  try { localStorage.setItem(KEY, JSON.stringify(groups)) } catch { /* private mode */ }
}

/** As it was left; one never pressed is open while one of its pages is. */
export function isGroupOpen(groups: MenuGroups, group: MenuGroup, holdsPage: boolean): boolean {
  return groups[group] ?? holdsPage
}
