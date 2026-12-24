// How full is full, said once. Six pages had four scales between them, and a
// disk at 69% was amber on the dashboard, green in its own list and amber again
// in the cluster's: a colour that is always on says nothing.
const HIGH = 70
const CRITICAL = 85

export type UsageLevel = 'normal' | 'high' | 'critical'

export function usageLevel(percent: number): UsageLevel {
  return percent >= CRITICAL ? 'critical' : percent >= HIGH ? 'high' : 'normal'
}

const FILL: Record<UsageLevel, string> = { normal: 'var(--primary)', high: 'var(--warning)', critical: 'var(--destructive)' }
const TEXT: Record<UsageLevel, string> = { normal: '', high: 'text-warning', critical: 'text-destructive' }

/** The colour of a bar, as a CSS value. */
export const usageFill = (percent: number) => FILL[usageLevel(percent)]
/** The class of the number beside it; '' while there is nothing to point out. */
export const usageText = (percent: number) => TEXT[usageLevel(percent)]
