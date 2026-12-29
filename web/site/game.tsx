import {
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type PointerEvent,
} from 'react'
import { Button } from '@/components/ui/button'
import { Code } from '@/components/code'
import { verdictText } from '@/components/panel'
import { Stretched } from '@/components/stretched'
import { Plinth } from '@/components/tower'
import { labelsFor } from '@/lib/label'
import type { Piece } from '@/types'
import { useIsWide } from '@/use-is-wide'
import change from './change.json'

const pieces = change.pieces as Piece[]
const labels = labelsFor(pieces)
const looseTotal = pieces.filter(({ verdict }) => verdict === 'loose').length
const farEnough = 48

/** The tower catches itself when a test holds the block that was pulled. */
const shake = (tower: HTMLElement | null) => {
  if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
  tower?.animate(
    { rotate: ['0deg', '1.1deg', '-0.8deg', '0.4deg', '0deg'] },
    { duration: 420, easing: 'cubic-bezier(0.23, 1, 0.32, 1)' },
  )
}

/** A real check, replayed. Every block looks the same until it is pulled. */
export const Game = () => {
  const [pulled, setPulled] = useState<ReadonlySet<string>>(new Set())
  const [last, setLast] = useState<Piece>()
  const tower = useRef<HTMLDivElement>(null)
  const perRow = useIsWide(1280) ? 3 : 2
  const rows = Array.from(
    { length: Math.ceil(pieces.length / perRow) },
    (_, index) => pieces.slice(index * perRow, (index + 1) * perRow),
  )

  const pull = (piece: Piece) => {
    setLast(piece)
    setPulled((before) => new Set(before).add(piece.key))
    if (piece.verdict !== 'loose') shake(tower.current)
  }
  const found = pieces.filter(
    ({ key, verdict }) => verdict === 'loose' && pulled.has(key),
  ).length
  const isDone = pulled.size === pieces.length

  const move = (event: KeyboardEvent) => {
    const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[
      event.key
    ]
    if (step === undefined) return
    event.preventDefault()
    const blocks = [...(tower.current?.querySelectorAll('button') ?? [])]
    blocks[
      blocks.indexOf(document.activeElement as HTMLButtonElement) + step
    ]?.focus()
  }

  return (
    <div className="grid gap-x-16 gap-y-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,20rem)] lg:grid-rows-[auto_1fr] xl:grid-cols-[minmax(0,1fr)_minmax(0,30rem)]">
      <div
        aria-live="polite"
        aria-atomic
        className="sticky top-0 z-10 min-w-0 bg-paper py-3 lg:static lg:order-1 lg:col-start-2 lg:py-0"
      >
        <p className="display text-4xl [font-stretch:75%] tabular-nums sm:text-5xl">
          {found} of {looseTotal} found
        </p>
        <div className="mt-2 min-h-20 lg:mt-6 lg:min-h-16">
          <p className="text-xl leading-tight font-semibold text-balance lg:text-2xl">
            {last
              ? verdictText(last)
              : isDone
                ? 'Take out any orange block, and every test still passes.'
                : 'This change passed its tests. Pull a block to see if they noticed it.'}
          </p>
          {last && (
            <p className="mt-1 truncate font-mono text-[0.8125rem] text-muted lg:hidden">
              {[...last.added, ...last.removed].find((line) => line.trim())}
            </p>
          )}
          {last?.verdict === 'held' && (
            <p className="mt-2 font-mono text-[0.8125rem] break-words text-muted">
              {last.heldBy.join(', ')}
            </p>
          )}
        </div>
      </div>
      <div className="min-w-0 [--pull:18px] [--reach:20px] sm:[--pull:40px] sm:[--reach:72px] lg:row-span-2 lg:row-start-1">
        <div
          ref={tower}
          role="toolbar"
          tabIndex={-1}
          aria-orientation="vertical"
          aria-label="Pieces of a real change"
          onKeyDown={move}
          className="grid origin-bottom gap-1 pr-10 pl-5 outline-none sm:pr-28 sm:pl-12"
        >
          {rows.map((row, index) => (
            <div
              key={row.map((piece) => piece.key).join()}
              className="layer flex h-11 gap-1 sm:h-14"
              style={
                {
                  '--lean':
                    (found / looseTotal) *
                    ((rows.length - index) / rows.length) ** 1.7,
                } as CSSProperties
              }
            >
              {row.map((piece, at) => (
                <Pullable
                  key={piece.key}
                  piece={piece}
                  side={at === 0 ? -1 : 1}
                  isBetween={at > 0 && at < row.length - 1}
                  isPulled={pulled.has(piece.key)}
                  isCurrent={last?.key === piece.key}
                  onPull={() => pull(piece)}
                />
              ))}
            </div>
          ))}
        </div>
        <Plinth command={change.command} />
      </div>

      <div className="min-w-0 lg:order-2 lg:col-start-2">
        {last && (
          <div>
            <Code piece={last} />
          </div>
        )}
        <Button
          variant="outline"
          className="mt-5"
          onClick={() => {
            setPulled(
              isDone ? new Set() : new Set(pieces.map(({ key }) => key)),
            )
            setLast(undefined)
          }}
        >
          {isDone ? 'Stack it again' : 'Pull every block'}
        </Button>
      </div>
    </div>
  )
}

type PullableProps = {
  piece: Piece
  side: -1 | 1
  isBetween: boolean
  isPulled: boolean
  isCurrent: boolean
  onPull: () => void
}

const Pullable = ({
  piece,
  side,
  isBetween,
  isPulled,
  isCurrent,
  onPull,
}: PullableProps) => {
  const start = useRef<number | null>(null)
  const wasDragged = useRef(false)
  const [drag, setDrag] = useState(0)
  const label = labels.get(piece.key) ?? ''

  const follow = (event: PointerEvent) => {
    if (start.current === null) return
    const distance = event.clientX - start.current
    if (Math.abs(distance) > 6) wasDragged.current = true
    setDrag(distance)
  }
  const letGo = () => {
    start.current = null
    setDrag(0)
    if (Math.abs(drag) >= farEnough) onPull()
  }

  return (
    <div className="slot min-w-0 flex-1">
      <button
        type="button"
        className="brick pull w-full px-2 sm:px-4"
        data-found={isPulled ? piece.verdict : undefined}
        data-dragging={drag !== 0}
        aria-current={isCurrent}
        aria-label={`${label}, line ${piece.line}, ${isPulled ? verdictText(piece) : 'not pulled yet'}`}
        style={
          {
            '--side': side,
            '--drag': `${drag}px`,
            // It would cover the name of the block next to it.
            ...(isBetween && { '--pull': '10px' }),
          } as CSSProperties
        }
        onPointerDown={(event) => {
          wasDragged.current = false
          if (isPulled) return
          start.current = event.clientX
          event.currentTarget.setPointerCapture(event.pointerId)
        }}
        onPointerMove={follow}
        onPointerUp={letGo}
        onPointerCancel={() => {
          start.current = null
          setDrag(0)
        }}
        onClick={(event) => {
          // A mouse sends a click after a drag. A key press has no detail.
          if (event.detail > 0 && wasDragged.current) wasDragged.current = false
          else onPull()
        }}
      >
        <Stretched
          text={label}
          height={32}
          className="pointer-events-none block w-full min-w-0"
        />
      </button>
    </div>
  )
}
