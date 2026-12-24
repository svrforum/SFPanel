import { expect, it } from 'vitest'
import { usageFill, usageLevel, usageText } from './usage'

it('draws nothing out until something is getting full', () => {
  expect([0, 69.9, 70, 84.9, 85, 100].map(usageLevel)).toEqual(['normal', 'normal', 'high', 'high', 'critical', 'critical'])
  expect(usageText(50)).toBe('')
  expect(usageFill(90)).toBe('var(--destructive)')
})
