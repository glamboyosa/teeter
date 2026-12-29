import type { CSSProperties, ReactNode } from 'react'
import { Stretched } from '@/components/stretched'
import { Wordmark } from '@/components/wordmark'
import { labelsFor } from '@/lib/label'
import type { Piece } from '@/types'
import change from '../change.json'
import { install, site } from '../links'

const pieces = change.pieces as Piece[]
const labels = labelsFor(pieces)
const perRow = 3
const rows = Array.from({ length: Math.ceil(pieces.length / perRow) }, (_, i) =>
  pieces.slice(i * perRow, (i + 1) * perRow),
)
const looseTotal = pieces.filter(({ verdict }) => verdict === 'loose').length

/** The line that stops a folder being read twice, and Codex wrote a test for. */
const star = pieces.findIndex(({ line }) => line === 251)

// Seconds at which each part of the story starts.
const cut = { pull: 2.9, sum: 9.6, star: 12, asked: 14.6, held: 16.4, end: 19 }
export const length = 23

/** The first pulls are slow enough to follow. The rest speed up. */
const order = [10, 18, 3, 9, 25, 0, 14, 20, 6, 4, 23, 12, 26, 2, 16, 8, 21]
const queue = [
  ...order,
  ...[...pieces.keys()].filter((i) => !order.includes(i)),
]
const pulls = new Map<number, { from: number; takes: number }>()
let next = cut.pull
for (const [turn, index] of queue.entries()) {
  const takes = turn < 3 ? 0.95 : Math.max(0.22, 0.6 - turn * 0.04)
  pulls.set(index, { from: next, takes })
  next += turn < 3 ? takes * 0.9 : takes * 0.55
}

const between = (time: number, from: number, takes: number) =>
  Math.min(1, Math.max(0, (time - from) / takes))
const easeOut = (x: number) => 1 - (1 - x) ** 4
const easeInOut = (x: number) =>
  x < 0.5 ? 8 * x ** 4 : 1 - (-2 * x + 2) ** 4 / 2

type Look = 'new' | 'pulled' | 'held' | 'loose' | 'stuck'

const colours: Record<Look, CSSProperties> = {
  new: {
    background: 'var(--paper)',
    boxShadow: 'inset 0 0 0 2px var(--ink)',
  },
  pulled: {
    background: 'var(--paper)',
    boxShadow: 'inset 0 0 0 2px var(--ink)',
    zIndex: 2,
  },
  held: { background: 'var(--ink)', color: 'var(--paper)' },
  loose: { background: 'var(--loose)', color: 'var(--on-loose)', zIndex: 1 },
  stuck: { background: 'var(--hollow)' },
}

type Pose = { look: Look; out: number; drop: number }

/** Where one block is, and what is known about it, at a moment. */
const poseOf = (index: number, time: number): Pose => {
  const verdict = pieces[index]?.verdict as Look
  const row = rows.length - 1 - Math.floor(index / perRow)
  const drop =
    1 - easeOut(between(time, 0.5 + row * 0.13 + (index % 3) * 0.04, 0.5))
  const pull = pulls.get(index)
  if (!pull || time < pull.from) return { look: 'new', out: 0, drop }
  const answered = pull.from + pull.takes * 0.5
  const out = easeOut(between(time, pull.from, pull.takes * 0.5))
  if (time < answered) return { look: 'pulled', out, drop }
  const back = 1 - easeInOut(between(time, answered, pull.takes * 0.5))
  if (index === star && time >= cut.held) {
    const home = 1 - easeInOut(between(time, cut.held, 0.5))
    return { look: 'held', out: home, drop }
  }
  return { look: verdict, out: verdict === 'loose' ? 1 : back, drop }
}

/** A test that holds a block jolts the tower. */
const shakeAt = (time: number) => {
  const jolts = pieces.flatMap(({ verdict }, index) => {
    const pull = pulls.get(index)
    return verdict === 'held' && pull ? [pull.from + pull.takes * 0.5] : []
  })
  return [...jolts, cut.held].reduce((sum, at) => {
    const since = time - at
    if (since < 0 || since > 0.6) return sum
    return sum + 0.8 * Math.exp(-7 * since) * Math.sin(30 * since)
  }, 0)
}

const foundAt = (time: number) =>
  pieces.reduce((sum, { verdict }, index) => {
    const pull = pulls.get(index)
    if (verdict !== 'loose' || !pull) return sum
    const from = pull.from + pull.takes * 0.5
    const lost = index === star ? easeInOut(between(time, cut.held, 0.7)) : 0
    return sum + easeOut(between(time, from, 0.5)) - lost
  }, 0)

const Tower = ({ time }: { time: number }) => {
  const lean = foundAt(time) / looseTotal
  const isOnStar = time >= cut.star && time < cut.end
  return (
    <div className="absolute right-[104px] bottom-[44px] w-[528px]">
      <div
        className="grid origin-bottom gap-1"
        style={{ rotate: `${shakeAt(time)}deg` }}
      >
        {rows.map((row, at) => {
          const up = ((rows.length - at) / rows.length) ** 1.7 * lean
          return (
            <div
              key={row.map((piece) => piece.key).join()}
              className="flex h-[46px] gap-1"
              style={{
                transform: `translateX(${up * 46}px) rotate(${up * 2.6}deg)`,
              }}
            >
              {row.map((piece, column) => {
                const index = at * perRow + column
                const { look, out, drop } = poseOf(index, time)
                const side = column === 0 ? -1 : 1
                const reach = column === 1 ? 10 : 42
                return (
                  <div
                    key={piece.key}
                    className="slot flex-1"
                    style={{
                      opacity: drop < 1 ? 1 : 0,
                      transform: `translateY(${-drop * 260}px)`,
                    }}
                  >
                    <div
                      className="brick px-3"
                      style={{
                        ...colours[look],
                        transform: `translateX(${side * reach * out}px) rotate(${side * 1.4 * out}deg)`,
                        ...(isOnStar &&
                          index === star && {
                            zIndex: 3,
                            outline: '4px solid var(--ink)',
                            outlineOffset: 3,
                          }),
                      }}
                    >
                      <Stretched
                        text={labels.get(piece.key) ?? ''}
                        height={28}
                        className="block w-full"
                      />
                    </div>
                  </div>
                )
              })}
            </div>
          )
        })}
      </div>
      <div className="mt-1 rounded-block border-2 border-ink bg-paper px-4 py-2">
        <Stretched text={change.command} height={32} className="block w-full" />
      </div>
    </div>
  )
}

/** Words that arrive at one moment and leave at another. */
const Words = ({
  time,
  from,
  to,
  children,
}: {
  time: number
  from: number
  to: number
  children: ReactNode
}) => {
  if (time < from || time >= to) return null
  const arrived = from === 0 ? 1 : easeOut(between(time, from, 0.45))
  return (
    <div
      className="absolute top-[132px] left-14 w-[450px]"
      style={{
        opacity: arrived,
        transform: `translateY(${(1 - arrived) * 18}px)`,
      }}
    >
      {children}
    </div>
  )
}

const Big = ({ children }: { children: ReactNode }) => (
  <p className="display text-[68px] leading-[0.98] [font-stretch:75%]">
    {children}
  </p>
)

const Small = ({ children }: { children: ReactNode }) => (
  <p className="mt-6 text-[25px] leading-[1.3] font-medium">{children}</p>
)

const Frame = ({ children }: { children: ReactNode }) => (
  <div className="relative h-[630px] w-[1200px] overflow-hidden bg-paper text-ink">
    {children}
  </div>
)

const Mark = () => (
  <div className="absolute top-12 left-14 origin-top-left scale-[1.35]">
    <Wordmark />
  </div>
)

export const Film = ({ time }: { time: number }) => {
  const found = pieces.filter(
    ({ verdict }, index) =>
      verdict === 'loose' && poseOf(index, time).look === 'loose',
  ).length
  const ending = easeInOut(between(time, cut.end, 0.7))
  const pressed = time >= cut.asked - 0.7
  return (
    <Frame>
      <Mark />
      <Words time={time} from={0} to={cut.pull}>
        <Big>Your agent says the tests pass.</Big>
      </Words>
      <Words time={time} from={cut.pull} to={cut.sum}>
        <Big>So Teeter deletes the code.</Big>
        <Small>One piece at a time. Then it runs the tests.</Small>
        <p className="mt-9 display text-[60px] [font-stretch:75%] tabular-nums">
          {found} loose
        </p>
      </Words>
      <Words time={time} from={cut.sum} to={cut.star}>
        <Big>{looseTotal} pieces are loose.</Big>
        <Small>Take out any orange block, and every test still passes.</Small>
      </Words>
      <Words time={time} from={cut.star} to={cut.asked}>
        <Big>Like this one.</Big>
        <p className="mt-6 rounded-block bg-loose px-4 py-3 font-mono text-[20px] text-on-loose">
          + m.browserLoading = true
        </p>
        <Small>It stops a folder being read twice.</Small>
        <p
          className="mt-7 inline-block rounded-block bg-ink px-6 py-4 text-[23px] font-semibold text-paper"
          style={{
            transform: `scale(${1 - 0.06 * Math.sin(Math.PI * between(time, cut.asked - 0.7, 0.3))})`,
          }}
        >
          {pressed ? 'Asked for a test' : 'Ask for a test'}
        </p>
      </Words>
      <Words time={time} from={cut.asked} to={cut.held}>
        <Big>Your agent writes it.</Big>
        <Small>Teeter deletes the line again to check.</Small>
      </Words>
      <Words time={time} from={cut.held} to={length}>
        <Big>Now a test fails without it.</Big>
        <p className="mt-6 font-mono text-[17px] leading-[1.5] text-muted">
          TestAddDoesNotRepeat
          <br />
          PendingDirectoryRead
        </p>
      </Words>
      <Tower time={time} />
      <div
        className="absolute inset-0 z-10 flex flex-col justify-center bg-ink px-20 text-paper"
        style={{ transform: `translateY(${(1 - ending) * 100}%)` }}
      >
        <p className="display text-[100px] leading-[0.98] [font-stretch:75%]">
          Find the code
          <br />
          your tests miss.
        </p>
        <p className="mt-10 font-mono text-[25px]">{install}</p>
        <p className="mt-4 text-[25px] font-semibold">
          {site.replace('https://', '')}
        </p>
      </div>
    </Frame>
  )
}

/** The picture shown when someone shares a link to the site. */
export const Card = () => (
  <Frame>
    <Mark />
    <div className="absolute top-[132px] left-14 w-[470px]">
      <p className="display text-[92px] leading-[0.96] [font-stretch:75%]">
        Your tests passed. What did they miss?
      </p>
    </div>
    <Tower time={cut.sum} />
  </Frame>
)
