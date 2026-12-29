import { useCallback, useEffect, useRef, useState } from 'react'
import type { Choice, State } from './types'

const post = async (path: string, body?: unknown) => {
  const response = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body ?? {}),
  })
  if (!response.ok) throw new Error((await response.text()).trim())
  return response
}

/** Follows the project on this machine and sends the person's choices to it. */
export const useTeeter = () => {
  const [state, setState] = useState<State | null>(null)
  const [isOffline, setIsOffline] = useState(false)
  const [problem, setProblem] = useState('')

  useEffect(() => {
    const events = new EventSource('/api/events')
    events.addEventListener('message', (event: MessageEvent<string>) => {
      setState(JSON.parse(event.data) as State)
      setIsOffline(false)
    })
    events.addEventListener('error', () => setIsOffline(true))
    return () => events.close()
  }, [])

  // Leaving the note box saves it, and the same click can press Undo. The
  // requests go one at a time, so the server sees them in that order.
  const queue = useRef(Promise.resolve())
  const act = useCallback((work: () => Promise<unknown>) => {
    const inTurn = async (earlier: Promise<void>) => {
      await earlier
      setProblem('')
      try {
        await work()
      } catch (error) {
        setProblem(error instanceof Error ? error.message : String(error))
      }
    }
    queue.current = inTurn(queue.current)
    return queue.current
  }, [])

  const decide = useCallback(
    (key: string, choice: Choice | 'done' | '', note = '') =>
      act(async () => {
        const response = await post('/api/decide', { key, choice, note })
        setState((await response.json()) as State)
      }),
    [act],
  )
  const clearProblem = useCallback(() => setProblem(''), [])
  const check = useCallback(() => act(() => post('/api/check')), [act])
  const stop = useCallback(() => act(() => post('/api/stop')), [act])

  return { state, isOffline, problem, clearProblem, decide, check, stop }
}
