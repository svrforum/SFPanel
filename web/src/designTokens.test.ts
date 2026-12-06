import { describe, expect, it } from 'vitest'

// Every source file under src, as text.
const sources = import.meta.glob('./**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }) as Record<string, string>
const files = Object.entries(sources).filter(([path]) => !/\.test\.tsx?$/.test(path))

// What a screen writes by hand in place of a token: a size, a colour or a
// corner that no token names, so a change to the tokens passes it by. The
// screens are being moved onto the tokens a group at a time; until the last
// is, the number of these may fall and may not rise.
const offScale = {
  // text-[13px]: a size outside the type scale (text-body, text-caption, …).
  arbitraryTextSize: /\btext-\[[0-9.]+(?:px|rem)\]/g,
  // bg-red-500: a palette colour, which no theme re-colours.
  paletteColour: /\b(?:bg|text|border|ring|fill|stroke|outline|from|to|via)-(?:red|blue|green|yellow|amber|orange|emerald|sky|slate|gray|zinc|neutral|stone|purple|violet|pink|rose|indigo|teal|cyan|lime|fuchsia)-[0-9]{2,3}\b/g,
  // #3182f6 in a component: the same, by another spelling.
  hexColour: /#[0-9a-fA-F]{6}\b/g,
  // rounded-[10px]: a corner outside the radius scale.
  arbitraryRadius: /\brounded(?:-[a-z]{1,2})?-\[[^\]]+\]/g,
}

// Measured when the check was written (design foundation, slice 1A). Lower a
// number when a change lowers the count; a change that raises one is writing
// a new value by hand.
const ceiling: Record<keyof typeof offScale, number> = {
  arbitraryTextSize: 1912,
  paletteColour: 103,
  hexColour: 88,
  arbitraryRadius: 3,
}

function count(pattern: RegExp, only?: (path: string) => boolean): number {
  let n = 0
  for (const [path, text] of files) {
    if (only && !only(path)) continue
    n += text.match(pattern)?.length ?? 0
  }
  return n
}

describe('values written by hand in place of a design token', () => {
  it('do not grow in number', () => {
    const measured = {
      arbitraryTextSize: count(offScale.arbitraryTextSize),
      paletteColour: count(offScale.paletteColour),
      hexColour: count(offScale.hexColour, (path) => path.endsWith('.tsx')),
      arbitraryRadius: count(offScale.arbitraryRadius),
    }
    const over = (Object.keys(ceiling) as (keyof typeof ceiling)[])
      .filter((key) => measured[key] > ceiling[key])
      .map((key) => `${key}: ${measured[key]} now, ${ceiling[key]} allowed`)
    expect(over).toEqual([])
  })

  it('never include a transition of every property', () => {
    // `transition-all` animates layout as well as paint; a transition names what changes.
    expect(count(/\btransition-all\b/g)).toBe(0)
  })
})
