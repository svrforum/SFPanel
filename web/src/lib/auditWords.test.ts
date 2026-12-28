import { expect, it } from 'vitest'
import type { TFunction } from 'i18next'
import { auditWords } from './auditWords'

const t = ((key: string) => key.replace('settings.audit.', '')) as unknown as TFunction
it.each([
  ['POST', '/api/v1/auth/login#success', 200, 'signedIn'],
  ['POST', '/api/v1/auth/login#unknown_user', 401, 'wrongPassword'],
  ['POST', '/api/v1/auth/login#invalid_totp', 401, 'wrongCode'],
  ['POST', '/api/v1/auth/password_change#invalid_password', 401, 'passwordNotChanged'],
  ['DELETE', '/api/v1/auth/2fa_disable#success', 200, 'twoFAOff'],
  ['DELETE', '/api/v1/auth/session_end#one', 200, 'deviceEnded'],
  ['DELETE', '/api/v1/auth/session_end#others', 200, 'devicesEnded'],
  ['WS', '/ws/ai/attach', 101, 'terminal'],
  ['WS', '/ws/docker/containers/abc/exec', 101, 'containerShell'],
  ['POST', '/api/v1/system/restore/file', 200, 'restore'],
  ['PUT', '/api/v1/files/write', 200, 'PUT /files/write'],
  ['POST', '/api/v1/auth/login#something_new', 401, 'POST /auth/login (something_new)'],
])('%s %s, %i, is said as %s', (method, path, status, said) => {
  expect(auditWords({ method, path, status }, t)).toBe(said)
})
