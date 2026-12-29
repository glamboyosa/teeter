import { partsOf } from '@/lib/tower'
import type { Part, Piece } from '@/types'

const Line = ({
  mark,
  text,
  tone,
}: {
  mark: string
  text: string
  tone: string
}) => (
  <div className={`flex min-w-max gap-3 px-4 ${tone}`}>
    <span aria-hidden className="w-2 shrink-0 select-none">
      {mark}
    </span>
    <span className="whitespace-pre">{text || ' '}</span>
  </div>
)

const Edit = ({ part, isLoose }: { part: Part; isLoose: boolean }) => (
  <div>
    {part.before.map((text, index) => (
      <Line key={`b${index}`} mark="" text={text} tone="text-muted" />
    ))}
    {part.removed.map((text, index) => (
      <Line
        key={`r${index}`}
        mark="-"
        text={text}
        tone="text-muted line-through decoration-muted/60"
      />
    ))}
    {part.added.map((text, index) => (
      <Line
        key={`a${index}`}
        mark="+"
        text={text}
        tone={isLoose ? 'bg-loose text-on-loose' : 'bg-hollow'}
      />
    ))}
    {part.after.map((text, index) => (
      <Line key={`c${index}`} mark="" text={text} tone="text-muted" />
    ))}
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
