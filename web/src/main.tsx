import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './i18n'
// The typeface ships in the bundle: a panel on a network with no route out
// still draws in it. 92 slices by unicode-range, so a page fetches only the
// few its text uses.
import '@fontsource-variable/pretendard/dynamic-subset.css'
import './index.css'
import { initTheme } from './lib/theme'
import { api } from './lib/api'
import { watchForNewVersion } from './lib/newVersion'
import { adoptUrlNode } from './lib/serverScope'
import App from './App'

// Activate theming: re-sync the stored preference applied by the index.html
// pre-paint script and start honouring live OS theme changes.
initTheme()

// An open tab after the panel was updated: when it loads the new version, and
// what it does when a part it needs is gone with the old one.
watchForNewVersion()

// A server named in the address is the one the first request asks, before any
// page reads the stored choice.
adoptUrlNode(window.location.search, localStorage, (id) => api.setCurrentNode(id))

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
