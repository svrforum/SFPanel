import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it } from 'vitest'
import { Row, RowList } from './RowList'

const draw = (row: React.ReactNode) => renderToStaticMarkup(<MemoryRouter><RowList label="Servers">{row}</RowList></MemoryRouter>)
/** What stands inside the first element of that tag. */
const inside = (html: string, tag: string) => html.match(new RegExp(`<${tag}[ >].*?</${tag}>`))?.[0] ?? ''

describe('a list of rows', () => {
  it('is a list, named when it is given a name', () => {
    expect(draw(<Row title="alpha" />)).toMatch(/^<ul aria-label="Servers"[^>]*><li/)
  })

  // A button inside a link is neither: a screen reader names one of them and a
  // finger lands on the other.
  it('keeps what can be done with a row beside the link, never in it', () => {
    const html = draw(<Row to="/dashboard?node=a-1" title="alpha" meta="Leader · 0.110.0" value="23%" lead={<i data-mark="" />} actions={<button data-menu="">Menu</button>} />)
    const link = inside(html, 'a')
    expect(link).toContain('href="/dashboard?node=a-1"')
    for (const part of ['alpha', 'Leader · 0.110.0', '23%', 'data-mark']) expect(link).toContain(part)
    expect(link).not.toContain('data-menu')
    expect(html).toContain('data-menu')
  })

  it('is one button where it opens something in place', () => {
    const html = draw(<Row onClick={() => {}} title="alpha" actions={<a href="/x">X</a>} />)
    const button = inside(html, 'button')
    expect(button).toMatch(/^<button type="button"/)
    expect(button).toContain('alpha')
    expect(button).not.toContain('href="/x"')
  })

  it('is neither where it opens nothing', () => {
    const html = draw(<Row title="alpha" meta="stopped" />)
    expect(html).not.toMatch(/<a |<button/)
  })

  it('says trouble in red where the row says what is wrong, not in the name', () => {
    const html = draw(<Row tone="danger" title={<b>alpha</b>} meta={<b>No answer</b>} />)
    expect(html).toMatch(/text-destructive[^>]*><b>No answer/)
    expect(html).not.toMatch(/text-destructive[^>]*><b>alpha/)
  })
})
