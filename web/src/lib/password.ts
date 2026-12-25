/** bcrypt takes no more (internal/feature/auth: maxHashablePasswordBytes). */
const MAX_BYTES = 72
const MIN_LENGTH = 12

/** What the server would refuse a new password for, known before it is sent. */
export function passwordProblem(password: string): 'short' | 'long' | null {
  if (password.length < MIN_LENGTH) return 'short'
  return new TextEncoder().encode(password).length > MAX_BYTES ? 'long' : null
}

/** What an authenticator's code is typed as: six digits, whatever else was pasted with them. */
export const digits = (value: string) => value.replace(/\D/g, '').slice(0, 6)
