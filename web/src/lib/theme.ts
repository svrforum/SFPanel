// Theme activation. The token system in index.css ships a complete `.dark`
// palette, but nothing ever toggled the `.dark` class — so dark mode was dead
// and every dark token unused. This module is the single owner of that toggle.
//
// Precedence: an explicit user choice ('light' | 'dark') stored in localStorage
// wins; otherwise we follow the OS via prefers-color-scheme ('system', the
// default) and live-update when the OS flips. The first paint is handled by a
// tiny inline script in index.html (see THEME_PREPAINT) so there's no
// light-to-dark flash before this module loads.

export type ThemePref = 'light' | 'dark' | 'system'

const STORAGE_KEY = 'sfpanel-theme'

export function getThemePref(): ThemePref {
  const v = localStorage.getItem(STORAGE_KEY)
  return v === 'light' || v === 'dark' || v === 'system' ? v : 'system'
}

function systemPrefersDark(): boolean {
  return window.matchMedia('(prefers-color-scheme: dark)').matches
}

export function resolveTheme(pref: ThemePref): 'light' | 'dark' {
  return pref === 'system' ? (systemPrefersDark() ? 'dark' : 'light') : pref
}

// The page's own background in each theme (--background in index.css): the
// browser's bar above the page is drawn in it, so the two read as one.
export const THEME_COLOR = { light: '#f2f4f6', dark: '#101014' } as const

function apply(pref: ThemePref) {
  const dark = resolveTheme(pref) === 'dark'
  const root = document.documentElement
  if (root.classList.contains('dark') !== dark) {
    // Every colour on the page changes at once. Left to their transitions
    // they each cross the greys between at their own pace and the switch
    // smears: they are held still while the class changes, the new styles
    // are computed with them held, and they are let go a frame later.
    root.classList.add('theme-switching')
    root.classList.toggle('dark', dark)
    void getComputedStyle(root).backgroundColor
    requestAnimationFrame(() => requestAnimationFrame(() => root.classList.remove('theme-switching')))
  }
  const meta = document.querySelector('meta[name="theme-color"]')
  if (meta) meta.setAttribute('content', dark ? THEME_COLOR.dark : THEME_COLOR.light)
}

export function setThemePref(pref: ThemePref) {
  localStorage.setItem(STORAGE_KEY, pref)
  apply(pref)
  window.dispatchEvent(new CustomEvent('sfpanel:themechange'))
}

// initTheme is called once at startup. It re-applies the stored preference (the
// inline pre-paint script already set the class; this keeps them in sync) and
// attaches a listener so a live OS theme switch is honoured while in 'system'.
export function initTheme() {
  apply(getThemePref())
  window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
    if (getThemePref() === 'system') {
      apply('system')
      window.dispatchEvent(new CustomEvent('sfpanel:themechange'))
    }
  })
}
