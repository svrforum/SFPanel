import { Fragment } from 'react'
import { cn } from '@/lib/utils'

/** Wider than this, in Latin letters, a fact may have to break: a path, a sentence. */
const WHOLE = 22

/** A Korean letter is as wide as two Latin ones. */
const widthOf = (text: string) => [...text].reduce((sum, letter) => sum + (letter >= 'ᄀ' ? 2 : 1), 0)

/** One of the line's facts; with a class, set off from the others. */
export type Fact = string | { text: string; className: string }

/**
 * Small facts in one line: "paperless-demo · alpha-node · 3시간 전". Where they
 * do not fit, the line breaks between two of them: not inside "3시간 전", nor
 * at the hyphen of a name. The dot stays with the one before it; empty ones
 * are left out.
 */
export function MetaLine({ facts }: { facts: Fact[] }) {
  const said = facts.map((fact) => (typeof fact === 'string' ? { text: fact, className: '' } : fact)).filter(({ text }) => text !== '')
  return said.map(({ text, className }, i) => (
    <Fragment key={i}>
      {i > 0 && ' '}
      <span className={cn(widthOf(text) <= WHOLE && 'whitespace-nowrap')}>
        {className ? <span className={className}>{text}</span> : text}
        {i < said.length - 1 && ' ·'}
      </span>
    </Fragment>
  ))
}
