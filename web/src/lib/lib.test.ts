import { describe, expect, it } from 'vitest'
import type { Decision, Piece } from '@/types'
import { labelsFor } from './label'
import { promptFor } from './prompt'
import { leanOf, lookOf, stack } from './tower'

let count = 0
const piece = (over: Partial<Piece> = {}): Piece => {
  const id = `p${count++}`
  return {
    id,
    key: id,
    file: 'src/cart.ts',
    line: 4,
    removed: [],
    added: ['total()'],
    before: [],
    after: [],
    more: [],
    whole: false,
    verdict: 'loose',
    heldBy: [],
    wording: false,
    millis: 0,
    ...over,
  }
}

const decided = (of: Piece, choice: Decision['choice']) => ({
  [of.key]: { choice, note: '', piece: of },
})

describe('labelsFor', () => {
  const labelOf = (over: Partial<Piece>) => {
    const only = piece(over)
    return labelsFor([only]).get(only.key)
  }

  it.each([
    ['func (m Model) Update(msg Msg) {', 'Update'],
    ['const total = 4', 'total'],
    ['  m.isLoading = false', 'isLoading'],
    ['if total == limit {', 'total'],
    ['return fmt.Sprintf("total %d", price)', 'price'],
    ['  "example.com/shop/shipping"', 'shipping'],
    ['}', 'line 4'],
  ])('names %s', (line, label) => {
    expect(labelOf({ added: [line] })).toBe(label)
  })

  it('uses the removed line when nothing was added', () => {
    expect(labelOf({ added: [], removed: ['applyTax(order)'] })).toBe(
      'applyTax',
    )
  })

  it('names a group of edits after its file', () => {
    expect(labelOf({ more: [piece()] })).toBe('cart.ts')
  })

  it('gives two pieces different names when it can', () => {
    const pair = [
      piece({ added: ['total(price)'] }),
      piece({ added: ['total(discount)'] }),
    ]
    expect(new Set(labelsFor(pair).values()).size).toBe(2)
  })
})

describe('the tower', () => {
  it('keeps every piece exactly once', () => {
    const pieces = [
      piece(),
      piece({ verdict: 'held' }),
      piece({ added: Array.from({ length: 30 }, () => 'x') }),
      piece({ verdict: 'stuck' }),
      piece(),
    ]
    const shown = stack(pieces, {}, 3)
      .flat()
      .map((block) => block.piece.key)
    expect(shown.toSorted()).toEqual(pieces.map(({ key }) => key).toSorted())
  })

  it('puts loose pieces where they can slide out', () => {
    const [row] = stack(
      [piece({ verdict: 'held' }), piece(), piece({ verdict: 'held' })],
      {},
      3,
    )
    const at = row?.findIndex((block) => block.look === 'loose')
    expect([0, 2]).toContain(at)
  })

  it('stands straight once every loose piece has an answer', () => {
    const loose = piece()
    const pieces = [loose, piece({ verdict: 'held' })]
    expect(leanOf(pieces, {})).toBeGreaterThan(0)
    expect(leanOf(pieces, decided(loose, 'fine'))).toBe(0)
  })

  it('forgets a choice once a test holds the piece', () => {
    const held = piece({ verdict: 'held' })
    expect(lookOf(held, decided(held, 'test'))).toBe('held')
  })

  it.each(['untried', 'unclear'] as const)(
    'shows an %s piece as one without an answer',
    (verdict) => {
      expect(lookOf(piece({ verdict }), {})).toBe('waiting')
    },
  )
})

describe('promptFor', () => {
  it('lists only open requests, with their notes and every edit', () => {
    const asked = piece({
      added: ['ship(5)'],
      more: [piece({ line: 90, added: ['pack()'] })],
    })
    const covered = piece({ added: ['done()'] })
    const text = promptFor(
      [
        {
          key: 'a',
          note: 'Costs 5.',
          status: 'asked',
          heldBy: [],
          piece: asked,
        },
        {
          key: 'b',
          note: '',
          status: 'covered',
          heldBy: ['t'],
          piece: covered,
        },
      ],
      'npm test',
    )
    expect(text).toContain('+ship(5)')
    expect(text).toContain('@@ line 90\n+pack()')
    expect(text).toContain('Costs 5.')
    expect(text).toContain('`npm test`')
    expect(text).not.toContain('done()')
  })
})
