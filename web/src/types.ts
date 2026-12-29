export type Verdict =
  'waiting' | 'held' | 'loose' | 'stuck' | 'untried' | 'unclear'

export type Choice = 'test' | 'fine' | 'out'

export type Part = {
  line: number
  removed: string[]
  added: string[]
  before: string[]
  after: string[]
}

export type Piece = Part & {
  id: string
  key: string
  file: string
  more: Part[]
  whole: boolean
  verdict: Verdict
  heldBy: string[]
  note?: string
  wording: boolean
  millis: number
}

export type Report = {
  id: string
  repo: string
  label: string
  command: string
  state: 'running' | 'done' | 'stopped'
  problem?: string
  output?: string
  baseMillis: number
  pulls: number
  pieces: Piece[]
  skipped: { file: string; why: string }[]
  tests: string[]
  bare: string[]
  hollow: boolean
  current: string
}

export type Decision = { choice: Choice; note: string; piece: Piece }

export type TestRequest = {
  key: string
  note: string
  status: 'asked' | 'covered' | 'changed'
  heldBy: string[]
  piece: Piece
}

export type State = {
  repo: string
  report: Report | null
  choices: Record<string, Decision>
  requests: TestRequest[]
  failed: string
  canStop: boolean
}
