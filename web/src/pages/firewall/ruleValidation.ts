// Shared input validation for the two UFW rule entry points
// (FirewallRules add/edit dialogs and the open ports' AddPortRuleDialog).

// Port validation: number, range (8000:8080), or service name — or a list of
// numbers and ranges (80,443,8000:8080), which the field's example has always
// shown and the check used to refuse. ufw takes a list of numbers only.
const PORT_REGEX = /^(?:[a-zA-Z0-9_-]+(?::[a-zA-Z0-9_-]+)?|\d+(?::\d+)?(?:,\d+(?::\d+)?)+)$/
// IPv4/CIDR validation (basic)
const IPV4_CIDR_REGEX = /^(\d{1,3}\.){3}\d{1,3}(\/\d{1,2})?$/
// IPv6/CIDR validation (basic: hex groups incl. '::' shorthand) — ufw accepts
// IPv6 sources (e.g. 2001:db8::/32), so the form must not reject them.
const IPV6_CIDR_REGEX = /^[0-9a-fA-F]{0,4}(:[0-9a-fA-F]{0,4}){1,7}(\/\d{1,3})?$/

// normalizePort drops the spaces the example puts after its commas; ufw takes
// none.
export function normalizePort(port: string): string {
  return port.trim().replace(/\s*,\s*/g, ',')
}

export function validatePort(port: string): boolean {
  return PORT_REGEX.test(normalizePort(port))
}

// ufw refuses a range or a list without tcp or udp.
export function portNeedsProtocol(port: string): boolean {
  return /[,:]/.test(normalizePort(port))
}

export type RuleFormErrors = { port?: string; protocol?: string; from?: string }

// ruleFormErrors names what is wrong with a rule form, field by field, as
// locale keys. A port left empty counts only once the form was submitted, so
// a fresh dialog does not open in red.
export function ruleFormErrors(form: { port: string; protocol: string; from: string }, submitted: boolean): RuleFormErrors {
  const errors: RuleFormErrors = {}
  const port = form.port.trim()
  if (!port) {
    if (submitted) errors.port = 'firewall.rules.portRequired'
  } else if (!validatePort(port)) {
    errors.port = 'firewall.rules.invalidPort'
  } else if (form.protocol === 'any' && portNeedsProtocol(port)) {
    errors.protocol = 'firewall.rules.portNeedsProtocol'
  }
  if (form.from.trim() && !validateFrom(form.from)) errors.from = 'firewall.rules.invalidIP'
  return errors
}

export function validateFrom(from: string): boolean {
  if (!from || from === 'any') return true
  const v = from.trim()
  return IPV4_CIDR_REGEX.test(v) || IPV6_CIDR_REGEX.test(v)
}

type ListedRule = { number: number; to: string; action: string; from: string; comment: string; v6: boolean }

/** The number to delete after an edit's replacement was added, or null when
 * there is nothing to delete.
 *
 * ufw does not always append. A replacement that differs from the old rule
 * only in its action or comment rewrites the old rule where it stands, and an
 * identical one is skipped: the list is no longer, and the number the edit
 * started from now names the rule that was just written. Deleting it removed
 * the rule the operator was editing. And when ufw does append, an IPv4 rule
 * goes in ahead of every IPv6 one, so an IPv6 row's number has moved up by the
 * time the delete runs and named its neighbour. So the old rule is found again
 * by what it says, in the list as it is after the add. */
export function ruleToDeleteAfterEdit(old: ListedRule, before: ListedRule[], after: ListedRule[]): number | null {
  if (after.length <= before.length) return null
  const same = (r: ListedRule) =>
    r.to === old.to && r.from === old.from && r.action === old.action && r.comment === old.comment && r.v6 === old.v6
  const found = after.filter(same)
  return found.length > 0 ? found[0].number : null
}
