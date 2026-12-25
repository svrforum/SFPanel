import { expect, it } from 'vitest'
import { passwordProblem } from './password'

it('counts the letters for the least and the bytes for the most', () => {
  expect(passwordProblem('a'.repeat(11))).toBe('short')
  expect(passwordProblem('a'.repeat(72))).toBeNull()
  expect(passwordProblem('a'.repeat(73))).toBe('long')
  expect(passwordProblem('가'.repeat(24))).toBeNull()
  expect(passwordProblem('가'.repeat(25))).toBe('long')
})
