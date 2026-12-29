import { partsOf } from '@/lib/tower'
import type { Part, Piece } from '@/types'

const Lines = ({
  mark = '',
  lines,
  tone = 'text-muted',
}: {
  mark?: string
  lines: string[]
  tone?: string
}) =>
  lines.length > 0 && (
    <div className={`flex min-w-max gap-3 px-4 whitespace-pre ${tone}`}>
      <span aria-hidden className="w-2 shrink-0 select-none">
        {lines.map(() => mark).join('\n')}
      </span>
      <span>{lines.map((line) => line || ' ').join('\n')}</span>
    </div>
  )

const Edit = ({ part, isLoose }: { part: Part; isLoose: boolean }) => (
  <div>
    <Lines lines={part.before} />
    <Lines
      mark="-"
      lines={part.removed}
      tone="text-muted line-through decoration-muted/60"
    />
    <Lines
      mark="+"
      lines={part.added}
      tone={isLoose ? 'bg-loose text-on-loose' : 'bg-hollow'}
    />
    <Lines lines={part.after} />
  </div>
)

/** The piece as it sits in the file, with the lines around it. */
export const Code = ({ piece }: { piece: Piece }) => (
  <div
    role="region"
    aria-label="Code"
    tabIndex={0}
    className="max-h-[36dvh] overflow-auto rounded-block border-2 border-ink py-3 font-mono text-[0.8125rem] leading-6 [tab-size:2] lg:max-h-[52dvh]"
  >
    <div className="grid min-w-max gap-6">
      {partsOf(piece).map((part) => (
        <Edit key={part.line} part={part} isLoose={piece.verdict === 'loose'} />
      ))}
    </div>
  </div>
)
