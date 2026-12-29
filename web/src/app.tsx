import { useEffect, useMemo, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { displayFace } from '@/components/stretched'
import { Panel } from '@/components/panel'
import { Plinth, Tower } from '@/components/tower'
import { Wordmark } from '@/components/wordmark'
import { fileName, labelsFor } from '@/lib/label'
import { promptFor } from '@/lib/prompt'
import { lookOf } from '@/lib/tower'
import type { Report, State } from '@/types'
import { useCopy } from '@/use-copy'
import { useIsWide } from '@/use-is-wide'
import { useTeeter } from '@/use-teeter'

export const App = () => {
  const { state, isOffline, problem, clearProblem, decide, check, stop } =
    useTeeter()
  const [hasType, setHasType] = useState(false)
  const [chosen, setChosen] = useState<string | null>(null)
  const isWide = useIsWide()
  const main = useRef<HTMLElement>(null)

  useEffect(() => {
    void displayFace().finally(() => setHasType(true))
  }, [])

  const report = state?.report ?? null
  const choices = state?.choices
  const open = useMemo(
    () =>
      report && choices
        ? report.pieces.filter((piece) => lookOf(piece, choices) === 'loose')
        : [],
    [report, choices],
  )
  const labels = useMemo(() => labelsFor(report?.pieces ?? []), [report])
  // A new check can regroup lines, so the chosen piece may no longer exist.
  const picked = report?.pieces.find((piece) => piece.key === chosen)
  const isDone = report !== null && report.state !== 'running'
  const piece = picked ?? (isWide && isDone ? open[0] : undefined)
  const next = open.find((candidate) => candidate.key !== piece?.key)

  useEffect(() => {
    document.title = state
      ? `${open.length > 0 ? `${open.length} loose · ` : ''}${state.repo}`
      : 'Teeter'
  }, [state, open.length])

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      // Closing the panel removes the note box, and only a blur saves it.
      if (document.activeElement instanceof HTMLTextAreaElement)
        document.activeElement.blur()
      setChosen(null)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  if (!state || !choices || !hasType) return null
  const isRunning = report?.state === 'running'

  return (
    <div className="mx-auto max-w-[92rem] px-5 pb-10 sm:px-8">
      <header className="mb-6 flex min-h-20 items-center justify-between gap-4 py-4">
        <div className="min-w-0 gap-3 sm:flex sm:items-baseline">
          <Wordmark />
          <p className="min-w-0 truncate text-muted">
            {report?.label ?? state.repo}
          </p>
        </div>
        {report && (!isRunning || state.canStop) && (
          <Button variant="outline" onClick={isRunning ? stop : check}>
            {isRunning ? 'Stop' : 'Check again'}
          </Button>
        )}
      </header>
      {((problem && !piece) || state.failed || isOffline) && (
        <p
          role="alert"
          className="sticky top-3 z-20 mb-4 rounded-block border-2 border-ink bg-paper px-4 py-3 font-semibold first-letter:uppercase"
        >
          {isOffline
            ? 'Teeter stopped on your computer. Run “teeter open” again.'
            : problem || state.failed}
        </p>
      )}

      <main ref={main} tabIndex={-1} className="outline-none">
        {!report && <Start onCheck={check} />}
        {report && report.pieces.length === 0 && !report.output && (
          <Headline>
            {report.state === 'running'
              ? 'Reading the change'
              : 'Nothing to pull'}
          </Headline>
        )}
        {report?.output && <Broken report={report} />}
        {report && report.pieces.length > 0 && !report.output && (
          <div className="grid gap-x-16 gap-y-8 lg:grid-cols-[minmax(0,1fr)_minmax(0,30rem)]">
            <div className="min-w-0">
              <Summary state={state} report={report} openCount={open.length} />
              <Tower
                report={report}
                labels={labels}
                choices={choices}
                perRow={isWide ? 3 : 2}
                selected={piece?.key ?? null}
                onSelect={(key) => {
                  clearProblem()
                  setChosen(key)
                }}
              />
              <Tally report={report} state={state} />
            </div>
            <div className="min-w-0">
              {piece && (
                <Panel
                  piece={piece}
                  label={labels.get(piece.key) ?? ''}
                  choices={choices}
                  problem={problem}
                  hasNext={next !== undefined}
                  onDecide={(choice) => {
                    setChosen(piece.key)
                    void decide(piece.key, choice)
                  }}
                  onNote={(note) => void decide(piece.key, 'test', note)}
                  onNext={() => {
                    clearProblem()
                    if (next) setChosen(next.key)
                  }}
                  onClose={() => setChosen(null)}
                />
              )}
            </div>
          </div>
        )}
        {report?.pieces.length === 0 && <Tally report={report} state={state} />}
        <TakenOut
          choices={choices}
          problem={problem}
          onUndo={(key) => {
            void decide(key, '')
            // The button that was pressed goes away.
            main.current?.focus({ preventScroll: true })
          }}
          onDone={(key) => {
            void decide(key, 'done')
            main.current?.focus({ preventScroll: true })
          }}
        />
      </main>
    </div>
  )
}

const TakenOut = ({
  choices,
  problem,
  onUndo,
  onDone,
}: {
  choices: State['choices']
  problem: string
  onUndo: (key: string) => void
  onDone: (key: string) => void
}) => {
  const [tried, setTried] = useState<string | null>(null)
  const out = Object.entries(choices).filter(
    ([, { choice }]) => choice === 'out',
  )
  if (out.length === 0) return null
  return (
    <section className="mt-12 max-w-[52rem]">
      <h2 className="mb-3 text-2xl font-semibold">Taken out</h2>
      <ul className="border-t-2 border-ink">
        {out.map(([key, { piece }]) => (
          <li
            key={key}
            className="flex items-center justify-between gap-4 border-b border-hollow py-2"
          >
            <div className="min-w-0 font-mono text-[0.8125rem]">
              <p className="break-all text-muted">
                {piece.file}:{piece.line}
              </p>
              <p className="truncate">
                {(piece.added.find((line) => line.trim()) ??
                  piece.removed.find((line) => line.trim())) ||
                  'blank lines'}
              </p>
            </div>
            {problem && tried === key && (
              <Button
                variant="quiet"
                className="ml-auto"
                onClick={() => onDone(key)}
              >
                I put it back
              </Button>
            )}
            <Button
              variant="outline"
              aria-label={`Put back ${piece.file} line ${piece.line}`}
              onClick={() => {
                setTried(key)
                onUndo(key)
              }}
            >
              Put back
            </Button>
          </li>
        ))}
      </ul>
    </section>
  )
}

const Headline = ({ children }: { children: React.ReactNode }) => (
  <h1 className="max-w-[14ch] display text-[clamp(2.75rem,7vw,6rem)] text-balance [font-stretch:75%]">
    {children}
  </h1>
)

const Start = ({ onCheck }: { onCheck: () => void }) => (
  <div className="grid justify-items-start gap-8 py-12">
    <Headline>Pull every piece. See what falls.</Headline>
    <Button onClick={onCheck}>Check this change</Button>
  </div>
)

const Broken = ({ report }: { report: Report }) => (
  <div className="grid gap-6">
    <Headline>Your tests already fail</Headline>
    <Plinth command={report.command} />
    <pre
      tabIndex={0}
      className="overflow-auto rounded-block bg-hollow p-4 font-mono text-[0.8125rem] leading-6"
    >
      {report.output}
    </pre>
  </div>
)

const Summary = ({
  state,
  report,
  openCount,
}: {
  state: State
  report: Report
  openCount: number
}) => {
  const loose = report.pieces.filter(
    (piece) => piece.verdict === 'loose',
  ).length
  const waiting = report.pieces.filter(
    (piece) => piece.verdict === 'waiting',
  ).length
  const isComplete =
    waiting === 0 &&
    report.pieces.every(
      ({ verdict }) => verdict !== 'untried' && verdict !== 'unclear',
    )
  const asked = state.requests.filter((request) => request.status === 'asked')

  const headline = () => {
    if (report.state === 'running')
      return report.baseMillis === 0
        ? 'Running your tests'
        : `${loose} loose, ${waiting} to go`
    if (loose === 0)
      return isComplete ? 'Nothing is loose' : 'Nothing loose so far'
    if (openCount === 0) return 'Every piece has an answer'
    return `${openCount} loose of ${report.pieces.length}`
  }

  return (
    <div className="mb-10 grid justify-items-start gap-4 sm:mb-14">
      <div className="flex w-full flex-wrap items-end justify-between gap-4">
        <div aria-live="polite">
          <Headline>{headline()}</Headline>
        </div>
        {asked.length > 0 && (
          <CopyRequest
            text={promptFor(asked, report.command)}
            count={asked.length}
          />
        )}
      </div>
      {report.hollow && (
        <p className="max-w-[40ch] text-lg">
          Your tests still pass with all of these pieces taken out at once.
        </p>
      )}
      {report.state === 'stopped' && (
        <p className="text-lg">The check stopped: {report.problem}.</p>
      )}
    </div>
  )
}

const CopyRequest = ({ text, count }: { text: string; count: number }) => {
  const button = useCopy(
    text,
    `Copy ${count === 1 ? 'test request' : `${count} test requests`}`,
  )
  return (
    <Button onClick={button.copy}>
      <span aria-live="polite">{button.label}</span>
    </Button>
  )
}

const Tally = ({ report, state }: { report: Report; state: State }) => {
  const count = (verdict: string) =>
    report.pieces.filter((piece) => piece.verdict === verdict).length
  const covered = state.requests.filter(
    (request) => request.status === 'covered',
  ).length
  const lines = [
    [count('held'), 'held by a test'],
    [covered, 'covered since you asked'],
    [count('stuck'), 'will not build without'],
    [count('untried'), 'not checked in time'],
    [count('unclear'), 'unclear, because a test is unreliable'],
  ] as const
  return (
    <ul className="mt-5 flex flex-wrap gap-x-6 gap-y-1 text-muted">
      {lines
        .filter(([total]) => total > 0)
        .map(([total, text]) => (
          <li key={text}>
            <span className="font-semibold text-ink tabular-nums">{total}</span>{' '}
            {text}
          </li>
        ))}
      {report.skipped.length > 0 && (
        <li>
          Not checked:{' '}
          {report.skipped.map(({ file }) => fileName(file)).join(', ')}
        </li>
      )}
    </ul>
  )
}
