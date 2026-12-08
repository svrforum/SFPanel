import { describe, expect, it } from 'vitest'
import { normalizePort, portNeedsProtocol, ruleFormErrors, validateFrom, validatePort, ruleToDeleteAfterEdit } from './ruleValidation'

// These two functions gate what reaches the UFW rule builder, so the cases
// below lean on rejecting shell metacharacters and accepting the address
// shapes ufw itself supports (notably IPv6, which an earlier revision of the
// form rejected outright).

describe('validatePort', () => {
  const cases: [name: string, input: string, want: boolean][] = [
    ['single port', '22', true],
    ['port range', '8000:8080', true],
    ['service name', 'ssh', true],
    ['service name with underscore and hyphen', 'my_svc-1', true],
    ['surrounding whitespace is trimmed away', '  22  ', true],
    ['empty string', '', false],
    ['protocol suffix', '80/tcp', false],
    ['comma-separated list', '22,80', true],
    ['list as the example writes it', '80, 443, 8000:8080', true],
    ['list of service names', 'ssh,http', false],
    ['empty list item', '80,,443', false],
    ['shell metacharacters', '22; rm -rf /', false],
    ['command substitution', '$(id)', false],
    ['space-separated pair', '22 80', false],
    ['newline injection', '22\nDROP', false],
    // The regex is a shape check only — it has no numeric range check, so an
    // out-of-range port is accepted here and rejected by ufw server-side.
    ['out-of-range port number', '99999', true],
    // A lone hyphen sits inside the allowed character class.
    ['lone hyphen', '-', true],
  ]

  it.each(cases)('%s', (_name, input, want) => {
    expect(validatePort(input)).toBe(want)
  })
})

describe('validateFrom', () => {
  const cases: [name: string, input: string, want: boolean][] = [
    ['empty means any', '', true],
    ['literal "any"', 'any', true],
    ['IPv4 address', '192.168.1.10', true],
    ['IPv4 CIDR', '10.0.0.0/8', true],
    ['IPv4 host CIDR', '10.0.0.1/32', true],
    ['IPv6 address', '2001:db8::1', true],
    ['IPv6 CIDR', '2001:db8::/32', true],
    ['IPv6 unspecified', '::', true],
    ['IPv6 full form', 'fe80:0000:0000:0000:0202:b3ff:fe1e:8329', true],
    ['surrounding whitespace is trimmed away', '  10.0.0.1  ', true],
    ['hostname', 'example.com', false],
    ['shell metacharacters', '10.0.0.1; id', false],
    ['space-separated pair', '10.0.0.1 10.0.0.2', false],
    ['whitespace only', '   ', false],
    // Case-sensitive: only the exact lowercase sentinel short-circuits, and
    // "ANY" matches neither address regex.
    ['uppercase ANY', 'ANY', false],
    // Both regexes are documented as "basic" — they check shape, not numeric
    // range, so an impossible IPv4 and an over-wide prefix are accepted. ufw
    // rejects them server-side.
    ['out-of-range IPv4 octets and prefix', '999.999.999.999/99', true],
    // Nine hex groups exceeds the {1,7} repeat, so an over-long IPv6 is
    // rejected even though shorter malformed ones are not.
    ['too many IPv6 groups', '1:2:3:4:5:6:7:8:9', false],
  ]

  it.each(cases)('%s', (_name, input, want) => {
    expect(validateFrom(input)).toBe(want)
  })
})

describe('normalizePort', () => {
  it('drops the spaces around commas, and only those', () => {
    expect(normalizePort(' 80, 443 ,8000:8080 ')).toBe('80,443,8000:8080')
    expect(normalizePort('22 80')).toBe('22 80')
  })
})

describe('portNeedsProtocol', () => {
  it('asks for tcp or udp for a range or a list, as ufw does', () => {
    expect(portNeedsProtocol('8000:8080')).toBe(true)
    expect(portNeedsProtocol('80, 443')).toBe(true)
    expect(portNeedsProtocol('22')).toBe(false)
    expect(portNeedsProtocol('ssh')).toBe(false)
  })
})

// The rule dialogs greyed out their Add button and never said why: an empty
// port showed nothing at all. The press now says, under the field.
describe('ruleFormErrors', () => {
  const form = (over: Partial<{ port: string; protocol: string; from: string }> = {}) => ({
    port: '22', protocol: 'tcp', from: '', ...over,
  })

  it('finds nothing wrong with a whole rule', () => {
    expect(ruleFormErrors(form(), true)).toEqual({})
  })

  it('asks for a port once the form was submitted, not before', () => {
    expect(ruleFormErrors(form({ port: '' }), false)).toEqual({})
    expect(ruleFormErrors(form({ port: '  ' }), true)).toEqual({ port: 'firewall.rules.portRequired' })
  })

  it('names a malformed port', () => {
    expect(ruleFormErrors(form({ port: '80/tcp' }), false)).toEqual({ port: 'firewall.rules.invalidPort' })
  })

  it('asks for tcp or udp for a range', () => {
    expect(ruleFormErrors(form({ port: '8000:8080', protocol: 'any' }), false)).toEqual({ protocol: 'firewall.rules.portNeedsProtocol' })
  })

  it('names a malformed source', () => {
    expect(ruleFormErrors(form({ from: 'example.com' }), false)).toEqual({ from: 'firewall.rules.invalidIP' })
  })
})

describe('ruleToDeleteAfterEdit', () => {
  const r = (number: number, to: string, o: Partial<{ action: string; from: string; comment: string; v6: boolean }> = {}) =>
    ({ number, to, action: 'ALLOW IN', from: 'Anywhere', comment: '', v6: false, ...o })
  it('deletes nothing when ufw rewrote the rule in place or skipped it', () => {
    const before = [r(1, '22/tcp'), r(2, '8080/tcp', { comment: 'a' })]
    // only the comment changed: same count, the rule at 2 is now the new one
    expect(ruleToDeleteAfterEdit(before[1], before, [r(1, '22/tcp'), r(2, '8080/tcp', { comment: 'b' })])).toBeNull()
    // nothing changed: skipped
    expect(ruleToDeleteAfterEdit(before[1], before, before)).toBeNull()
  })
  it('finds an IPv6 rule at the number it moved to', () => {
    const before = [r(1, '22/tcp'), r(2, '80/tcp'), r(3, '22/tcp (v6)', { from: 'Anywhere (v6)', v6: true }), r(4, '80/tcp (v6)', { from: 'Anywhere (v6)', v6: true })]
    const after = [r(1, '22/tcp'), r(2, '80/tcp'), r(3, '8080/tcp'), r(4, '22/tcp (v6)', { from: 'Anywhere (v6)', v6: true }), r(5, '80/tcp (v6)', { from: 'Anywhere (v6)', v6: true }), r(6, '8080/tcp (v6)', { from: 'Anywhere (v6)', v6: true })]
    expect(ruleToDeleteAfterEdit(before[3], before, after)).toBe(5)
  })
  it('keeps the old number for an IPv4 rule, which nothing moved', () => {
    const before = [r(1, '22/tcp'), r(2, '80/tcp')]
    expect(ruleToDeleteAfterEdit(before[1], before, [...before, r(3, '8080/tcp')])).toBe(2)
  })
})
