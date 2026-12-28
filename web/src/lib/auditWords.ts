import type { TFunction } from 'i18next'
import type { AuditLogEntry } from '@/types/api'

/**
 * What an entry of the log says was done, in words. One nobody has worded
 * keeps its method and address, which is what was asked of the panel.
 */
export function auditWords(entry: Pick<AuditLogEntry, 'method' | 'path' | 'status'>, t: TFunction): string {
  const [path, reason = ''] = entry.path.replace(/^\/api\/v1/, '').split('#')
  switch (path) {
    case '/auth/login':
      switch (reason) {
        case 'success': return t('settings.audit.signedIn')
        case 'invalid_password':
        case 'unknown_user': return t('settings.audit.wrongPassword')
        case 'invalid_totp': return t('settings.audit.wrongCode')
        case 'invalid_recovery': return t('settings.audit.wrongRecovery')
      }
      break
    case '/auth/logout': return t('settings.audit.signedOut')
    case '/auth/password_change': return entry.status < 400 ? t('settings.audit.passwordChanged') : t('settings.audit.passwordNotChanged')
    case '/auth/password_reset': if (entry.status < 400) return t('settings.audit.passwordReset'); break
    case '/auth/session_end': return t(reason === 'others' ? 'settings.audit.devicesEnded' : 'settings.audit.deviceEnded')
    case '/auth/2fa_verify': return entry.status < 400 ? t('settings.audit.twoFAOn') : t('settings.audit.twoFANotOn')
    case '/auth/2fa_disable': return entry.status < 400 ? t('settings.audit.twoFAOff') : t('settings.audit.twoFANotOff')
    case '/auth/2fa_recovery_regenerate': return t('settings.audit.recoveryMade')
    case '/ws/terminal':
    case '/ws/ai/attach': return t('settings.audit.terminal')
    case '/system/update': return t('settings.audit.update')
    case '/system/restore':
    case '/system/restore/file': return t('settings.audit.restore')
  }
  if (entry.method === 'WS' && /^\/ws\/docker\/.*exec/.test(path)) return t('settings.audit.containerShell')
  return `${entry.method} ${path}${reason && ` (${reason})`}`
}
