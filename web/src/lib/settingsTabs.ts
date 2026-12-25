/** The settings tabs, in their order on the page; the id is the ?tab= value. */
export const SETTINGS_TABS = ['account', 'browser', 'system', 'https', 'alerts', 'audit'] as const
export type SettingsTab = (typeof SETTINGS_TABS)[number]

/** What each is called; the Android app's search finds them by it. */
export const TAB_LABEL: Record<SettingsTab, string> = {
  account: 'settings.tabAccount',
  browser: 'settings.tabBrowser',
  system: 'settings.tabSystem',
  https: 'settings.tabHttps',
  alerts: 'settings.tabAlerts',
  audit: 'settings.tabAuditLog',
}

/** Other names each is looked for by ("Go to"); never shown. */
export const TAB_WORDS: Record<SettingsTab, string> = {
  account: 'password 2fa 비밀번호',
  browser: 'theme dark language 다크 테마 언어',
  system: 'backup restore 백업 복원',
  https: 'tls ca certificate 인증서',
  alerts: 'telegram discord 텔레그램 디스코드',
  audit: 'audit',
}

function isSettingsTab(value: string | null): value is SettingsTab {
  return (SETTINGS_TABS as readonly (string | null)[]).includes(value)
}

/** The tab an address opens: ?tab= when it names one; the system tab for the old ?scope=node; else account. */
export function settingsTab(search: string): SettingsTab {
  const params = new URLSearchParams(search)
  const tab = params.get('tab')
  if (isSettingsTab(tab)) return tab
  return params.get('scope') === 'node' ? 'system' : 'account'
}

/**
 * Where a tab's values live. The account is the replicated admin row; the
 * language and theme are this browser's. Alerts are both: where the panel's
 * own go is one for the cluster, and the rules an operator writes are local
 * tables nothing replicates, which each server judges with by itself.
 */
export function settingsTabScope(tab: SettingsTab): 'fleet' | 'browser' | 'server' | 'mixed' {
  if (tab === 'account') return 'fleet'
  if (tab === 'browser') return 'browser'
  return tab === 'alerts' ? 'mixed' : 'server'
}

/** Whether a tab shows one server's values, and its address names that server. */
export function settingsTabHasServer(tab: SettingsTab): boolean {
  const scope = settingsTabScope(tab)
  return scope === 'server' || scope === 'mixed'
}

/** The search an old settings address is replaced by — scope dropped, the tab it meant written, every other parameter kept in order; null when nothing to change. */
export function settingsRedirect(search: string): string | null {
  const params = new URLSearchParams(search)
  const scope = params.get('scope')
  if (scope === null) return null
  params.delete('scope')
  if (scope === 'node' && !isSettingsTab(params.get('tab'))) params.set('tab', 'system')
  const query = params.toString()
  return query ? `?${query}` : ''
}
