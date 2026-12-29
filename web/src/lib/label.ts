import type { Piece } from '@/types'

// Ordered from the most telling name in a line to the least.
const patterns = [
  /\bfunc\s+(?:\([^)]*\)\s*)?(\w+)/,
  /\b(?:function|def|class|interface|type|struct|enum|trait|fn|module|component)\s+(\w+)/,
  /\b(?:const|let|var|val)\s+(\w+)/,
  /(\w+)\s*(?::=|\+=|-=|=(?![=>]))/,
  /(\w+)\s*\(/,
  /^\s*["']?([\w-]+)["']?\s*:/,
]

const quoted = /"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'/g

const keywords = new Set(
  'if else for while switch case return break continue defer async await export default import from func function const let var try catch finally elif except with not and nil null none true false self this new err error string int bool len append make print println printf sprintf errorf log console map filter push length then'.split(
    ' ',
  ),
)

const isTelling = (name: string | undefined): name is string =>
  name !== undefined && name.length > 1 && !keywords.has(name.toLowerCase())

/** Names a developer might use to talk about this piece, best first. */
const candidatesFor = (piece: Piece): string[] => {
  if (piece.more.length > 0) return [fileName(piece.file)]
  const lines = piece.added.length > 0 ? piece.added : piece.removed
  // An import has no name outside its quotes, so its last word has to do.
  const lastWord = lines
    .join(' ')
    .match(/[A-Za-z_]\w+/g)
    ?.at(-1)
  const names = lines.flatMap((line) => {
    const code = line.replace(quoted, '')
    const matched = patterns.map((pattern) => pattern.exec(code)?.[1])
    const words = (code.match(/[A-Za-z_]\w+/g) ?? []).toSorted(
      (a, b) => b.length - a.length,
    )
    return [...matched, ...words].filter(isTelling)
  })
  return [...new Set([...names, ...[lastWord].filter(isTelling)])]
}

const longest = 22

/** Labels every piece, and avoids giving two pieces the same name. */
export const labelsFor = (pieces: Piece[]): Map<string, string> => {
  const labels = new Map<string, string>()
  const used = new Set<string>()
  for (const piece of pieces) {
    const names = candidatesFor(piece)
    const label =
      names.find((name) => !used.has(name)) ?? names[0] ?? `line ${piece.line}`
    used.add(label)
    labels.set(
      piece.key,
      label.length > longest ? `${label.slice(0, longest - 1)}…` : label,
    )
  }
  return labels
}

export const fileName = (path: string) => path.slice(path.lastIndexOf('/') + 1)
