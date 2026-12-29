import { partsOf } from '@/lib/tower'
import type { TestRequest } from '@/types'

const patch = ({ piece }: TestRequest) =>
  partsOf(piece)
    .flatMap((part) =>
      (piece.more.length > 0 ? [`@@ line ${part.line}`] : []).concat(
        part.removed.map((line) => `-${line}`),
        part.added.map((line) => `+${line}`),
      ),
    )
    .join('\n')

/** The request in plain text, for an agent that is not connected over MCP. */
export const promptFor = (requests: TestRequest[], command: string): string => {
  const asked = requests.filter((request) => request.status === 'asked')
  const parts = asked.map((request) => {
    const note = request.note ? `\n${request.note}` : ''
    return `${request.piece.file}:${request.piece.line}\n\`\`\`diff\n${patch(request)}\n\`\`\`${note}`
  })
  return [
    `Write a test for each piece of code below. Right now every test passes when it is taken out. Each new test must fail when its piece is missing. Do not change the code itself.`,
    ...parts,
    `Run \`${command}\`, then run \`teeter\` to check that these pieces are held.`,
  ].join('\n\n')
}
