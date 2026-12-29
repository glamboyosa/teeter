import { useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { lookOf } from '@/lib/tower'
import type { Choice, Decision, Piece } from '@/types'
import { Code } from './code'

type Props = {
  piece: Piece
  label: string
  choices: Record<string, Decision>
  problem: string
  hasNext: boolean
  onDecide: (choice: Choice | '') => void
  onNote: (note: string) => void
  onNext: () => void
  onClose: () => void
}

export const verdictText = (piece: Piece): string => {
  switch (piece.verdict) {
    case 'loose':
      return piece.more.length > 0
        ? 'Every test passes without these edits.'
        : 'Every test passes without this.'
    case 'held':
      if (piece.heldBy.length === 1) return 'One test fails without this.'
      if (piece.heldBy.length > 1)
        return `${piece.heldBy.length} tests fail without this.`
      return `Held, because ${piece.note || 'the test command fails without it'}.`
    case 'stuck':
      return 'This will not build without it, so the tests had no say.'
    case 'untried':
      return 'Not checked. Time ran out first.'
    case 'unclear':
      return 'The tests gave two different answers without this. One of them is unreliable.'
    case 'waiting':
      return 'Not checked yet.'
  }
}

const settledText: Record<Choice, string> = {
  test: 'You asked for a test.',
  fine: 'You said this is fine.',
  out: 'You took this out.',
}

export const Panel = ({
  piece,
  label,
  choices,
  problem,
  hasNext,
  onDecide,
  onNote,
  onNext,
  onClose,
}: Props) => {
  const choice =
    lookOf(piece, choices) === 'loose' ? undefined : choices[piece.key]
  const isLoose = piece.verdict === 'loose'
  const section = useRef<HTMLElement>(null)

  // A decision replaces the button that was pressed. Without this, the next
  // Tab would start again from the top of the page.
  useEffect(() => {
    if (document.activeElement === document.body)
      section.current?.focus({ preventScroll: true })
  }, [piece.key, choice])

  return (
    <section
      ref={section}
      tabIndex={-1}
      aria-label={`${label}, ${piece.file} line ${piece.line}`}
      className="fixed inset-x-0 bottom-0 z-10 max-h-[78dvh] overflow-y-auto border-t-4 border-ink bg-paper px-5 pt-4 pb-[max(1.25rem,env(safe-area-inset-bottom))] lg:sticky lg:top-8 lg:max-h-[calc(100dvh-4rem)] lg:border-0 lg:p-0"
    >
      <div className="flex items-start justify-between gap-4">
        <p className="pt-3 font-mono text-[0.8125rem] break-all text-muted lg:pt-0">
          {piece.more.length > 0 ? piece.file : `${piece.file}:${piece.line}`}
        </p>
        <Button variant="quiet" className="-mr-3 lg:hidden" onClick={onClose}>
          Close
        </Button>
      </div>
      <h2 className="mt-1 mb-4 text-2xl leading-tight font-semibold text-balance lg:mt-3">
        {verdictText(piece)}
      </h2>
      {piece.heldBy.length > 0 && (
        <ul className="mb-4 grid gap-1 font-mono text-[0.8125rem]">
          {piece.heldBy.map((name) => (
            <li key={name} className="break-words">
              {name}
            </li>
          ))}
        </ul>
      )}
      <Code piece={piece} />

      {problem && (
        <p role="alert" className="mt-4 font-semibold first-letter:uppercase">
          {problem}
        </p>
      )}
      {isLoose && !choice && (
        <div className="mt-5 grid grid-cols-2 gap-2 sm:grid-cols-3">
          <Button
            className="col-span-2 sm:col-span-1"
            onClick={() => onDecide('test')}
          >
            Ask for a test
          </Button>
          <Button variant="outline" onClick={() => onDecide('out')}>
            Take it out
          </Button>
          <Button variant="outline" onClick={() => onDecide('fine')}>
            It’s fine
          </Button>
        </div>
      )}
      {isLoose && choice && (
        <div className="mt-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="font-semibold">
              {settledText[choice.choice]}
              <Button
                variant="quiet"
                className="ml-1"
                onClick={() => onDecide('')}
              >
                Undo
              </Button>
            </p>
            {hasNext && <Button onClick={onNext}>Next loose piece</Button>}
          </div>
          {choice.choice === 'test' && (
            <Note key={piece.key} note={choice.note} onSave={onNote} />
          )}
        </div>
      )}
    </section>
  )
}

const Note = ({
  note,
  onSave,
}: {
  note: string
  onSave: (note: string) => void
}) => {
  const [text, setText] = useState(note)
  const saved = useRef(note)
  return (
    <label className="mt-3 grid gap-2 font-semibold">
      What should the test prove?
      <textarea
        rows={2}
        value={text}
        maxLength={2000}
        onChange={(event) => setText(event.target.value)}
        onBlur={() => {
          const trimmed = text.trim()
          if (trimmed === saved.current) return
          saved.current = trimmed
          onSave(trimmed)
        }}
        className="w-full resize-y rounded-block border-2 border-ink bg-paper px-3 py-2 text-base font-normal"
      />
    </label>
  )
}
