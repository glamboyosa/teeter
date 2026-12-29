import type { Decision, Part, Piece } from '@/types'

export type Look =
  'waiting' | 'held' | 'loose' | 'stuck' | 'asked' | 'fine' | 'out'

export type Block = { piece: Piece; look: Look; side: -1 | 1; share: number }

const longPiece = 14

export const lookOf = (
  piece: Piece,
  choices: Record<string, Decision>,
): Look => {
  if (piece.verdict === 'untried' || piece.verdict === 'unclear')
    return 'waiting'
  if (piece.verdict !== 'loose') return piece.verdict
  const choice = choices[piece.key]?.choice
  if (choice === undefined) return 'loose'
  return choice === 'test' ? 'asked' : choice
}

export const partsOf = (piece: Piece): Part[] => [piece, ...piece.more]

const sizeOf = (piece: Piece) =>
  partsOf(piece).reduce(
    (total, part) => total + part.added.length + part.removed.length,
    0,
  )

const isLoose = (piece: Piece) => piece.verdict === 'loose'

/**
 * Stacks pieces into rows, in file order. A long piece fills a row alone. In
 * a shared row, loose pieces go to the ends, where they can slide out.
 */
export const stack = (
  pieces: Piece[],
  choices: Record<string, Decision>,
  perRow: number,
): Block[][] => {
  const rows: Piece[][] = []
  let open: Piece[] | null = null
  for (const piece of pieces) {
    if (sizeOf(piece) >= longPiece) {
      rows.push([piece])
      open = null
      continue
    }
    if (open === null || open.length === perRow) {
      open = []
      rows.push(open)
    }
    open.push(piece)
  }

  return rows.map((row, index) => {
    const loose = row.filter(isLoose)
    const firm = row.filter((piece) => !isLoose(piece))
    // Odd rows start on the left, so the tower does not only bulge one way.
    const right = loose.filter((_, i) => (i + index) % 2 === 0)
    const left = loose.filter((_, i) => (i + index) % 2 === 1)
    const weights = row.map((piece) => Math.min(2, Math.sqrt(sizeOf(piece))))
    const total = weights.reduce((sum, weight) => sum + weight, 0)
    return [...left, ...firm, ...right].map((piece) => ({
      piece,
      look: lookOf(piece, choices),
      side: left.includes(piece) ? -1 : 1,
      share: Math.min(2, Math.sqrt(sizeOf(piece))) / total,
    }))
  })
}

/** How far the tower leans, from 0 (upright) to 1. */
export const leanOf = (
  pieces: Piece[],
  choices: Record<string, Decision>,
): number => {
  if (pieces.length === 0) return 0
  const open = pieces.filter(
    (piece) => lookOf(piece, choices) === 'loose',
  ).length
  return Math.min(1, (open / pieces.length) * 1.6)
}
