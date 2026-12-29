import { useRef, type CSSProperties, type KeyboardEvent } from 'react'
import { fileName } from '@/lib/label'
import { leanOf, stack, type Block, type Look } from '@/lib/tower'
import type { Decision, Report } from '@/types'
import { Stretched } from './stretched'

type Props = {
  report: Report
  labels: Map<string, string>
  choices: Record<string, Decision>
  perRow: number
  selected: string | null
  onSelect: (key: string) => void
}

const spoken: Record<Look, string> = {
  waiting: 'no answer yet',
  held: 'held by a test',
  loose: 'loose',
  stuck: 'will not build without it',
  asked: 'loose, test asked for',
  fine: 'loose, marked as fine',
  out: 'taken out',
}

const heightFor = (rows: number) =>
  Math.round(Math.min(72, Math.max(40, 560 / rows)))

export const Tower = ({
  report,
  labels,
  choices,
  perRow,
  selected,
  onSelect,
}: Props) => {
  const list = useRef<HTMLDivElement>(null)
  const rows = stack(report.pieces, choices, perRow)
  const height = heightFor(rows.length)
  const lean = leanOf(report.pieces, choices)
  const reachable = selected ?? rows[0]?.[0]?.piece.key

  const move = (event: KeyboardEvent) => {
    const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[
      event.key
    ]
    if (step === undefined) return
    event.preventDefault()
    const blocks = [
      ...(list.current?.querySelectorAll<HTMLButtonElement>('button') ?? []),
    ]
    const next =
      blocks[blocks.indexOf(document.activeElement as HTMLButtonElement) + step]
    next?.focus()
    next?.click()
  }

  return (
    <div className="[--pull:18px] [--reach:20px] sm:[--pull:40px] sm:[--reach:72px]">
      <div
        ref={list}
        onKeyDown={move}
        role="toolbar"
        tabIndex={-1}
        aria-orientation="vertical"
        aria-label="Pieces of this change"
        className="grid gap-1 pr-10 pl-5 outline-none sm:pr-28 sm:pl-12"
      >
        {rows.map((row, index) => {
          const up = (rows.length - index) / rows.length
          return (
            <div
              key={row.map((block) => block.piece.key).join()}
              className="layer flex gap-1"
              style={{ height, '--lean': lean * up ** 1.7 } as CSSProperties}
            >
              {row.map((block) => (
                <BlockButton
                  key={block.piece.key + block.piece.line}
                  block={block}
                  label={labels.get(block.piece.key) ?? ''}
                  height={height}
                  isPulling={report.current === block.piece.id}
                  isSelected={selected === block.piece.key}
                  isReachable={reachable === block.piece.key}
                  onSelect={onSelect}
                />
              ))}
            </div>
          )
        })}
      </div>
      <Plinth command={report.command} />
    </div>
  )
}

type BlockProps = {
  block: Block
  label: string
  height: number
  isPulling: boolean
  isSelected: boolean
  isReachable: boolean
  onSelect: (key: string) => void
}

const BlockButton = ({
  block,
  label,
  height,
  isPulling,
  isSelected,
  isReachable,
  onSelect,
}: BlockProps) => {
  const { piece, look, side, share } = block
  return (
    <div className="slot min-w-0" style={{ flex: `${share} 1 0` }}>
      <button
        type="button"
        className="brick w-full px-3 sm:px-4"
        data-look={look}
        data-pulling={isPulling}
        aria-current={isSelected}
        aria-label={`${label}, ${piece.file} line ${piece.line}, ${spoken[look]}`}
        tabIndex={isReachable ? 0 : -1}
        style={{ '--side': side } as CSSProperties}
        title={`${fileName(piece.file)}:${piece.line}`}
        onClick={() => onSelect(piece.key)}
      >
        <Stretched
          text={label}
          height={height * 0.62}
          className="block w-full min-w-0"
        />
      </button>
    </div>
  )
}

/** The tower stands on the command that runs the tests. */
export const Plinth = ({ command }: { command: string }) => (
  <div className="mt-1 rounded-block border-2 border-ink bg-paper px-4 py-3 sm:px-6">
    <Stretched text={command} height={34} className="block w-full" />
  </div>
)
