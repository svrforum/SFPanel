import { describe, expect, it } from 'vitest'
import { SETTINGS_TABS, settingsRedirect, settingsTab, settingsTabHasServer, settingsTabScope } from './settingsTabs'

describe('settingsTab', () => {
  it('opens the tab the address names', () => {
    expect(settingsTab('?tab=alerts')).toBe('alerts'); expect(settingsTab('?tab=https&node=m-2')).toBe('https')
  })
  // ?tab=browser, whose card is the account's last now, is one of those.
  it('opens account for none or an unknown one', () => { expect(settingsTab('')).toBe('account'); expect(settingsTab('?tab=nope')).toBe('account') })
  it('reads the old node scope as the system tab, unless a tab is named', () => {
    expect(settingsTab('?scope=node')).toBe('system'); expect(settingsTab('?scope=node&tab=audit')).toBe('audit')
  })
})

describe('settingsTabScope', () => {
  it('keeps the account on every server, the alerts on both, the rest on one server', () => {
    expect(SETTINGS_TABS.map(settingsTabScope)).toEqual(['fleet', 'mixed', 'server', 'server', 'server'])
  })
  it('names the server for every tab that shows one server\'s values', () => {
    expect(SETTINGS_TABS.filter(settingsTabHasServer)).toEqual(['alerts', 'system', 'https', 'audit'])
  })
})

describe('settingsRedirect', () => {
  it('writes the tab the old node scope meant', () => expect(settingsRedirect('?scope=node')).toBe('?tab=system'))
  it('writes the system tab over a tab that is none of the five', () => {
    expect(settingsRedirect('?scope=node&tab=nope')).toBe('?tab=system')
    expect(settingsTab('?scope=node&tab=nope')).toBe('system')
  })
  it('drops the scope and keeps the tab and the server, in order', () => {
    expect(settingsRedirect('?scope=node&tab=audit&node=a-1')).toBe('?tab=audit&node=a-1')
    expect(settingsRedirect('?node=a-1&scope=node')).toBe('?node=a-1&tab=system')
  })
  it('drops any other scope without choosing a tab', () => expect(settingsRedirect('?scope=cluster')).toBe(''))
  it('leaves a current address alone', () => { expect(settingsRedirect('?tab=alerts&node=a-1')).toBeNull(); expect(settingsRedirect('')).toBeNull() })
})
