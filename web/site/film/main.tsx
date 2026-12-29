import { flushSync } from 'react-dom'
import { createRoot } from 'react-dom/client'
import { displayFace } from '@/components/stretched'
import { Card, Film, length } from './film'
import '@fontsource-variable/anybody/standard.css'
import '@fontsource-variable/instrument-sans/index.css'
import '@fontsource-variable/jetbrains-mono/index.css'
import '../site.css'
import './film.css'

declare global {
  interface Window {
    /** Draws one moment of the film. capture.mjs calls it for every frame. */
    seek: (seconds: number) => void
    /** How long the film is, in seconds. */
    filmLength: number
  }
}

const element = document.getElementById('root')
if (!element) throw new Error('index.html has no #root')

await displayFace()
await Promise.all([
  document.fonts.load('600 20px "Instrument Sans Variable"'),
  document.fonts.load('500 20px "JetBrains Mono Variable"'),
])
const root = createRoot(element)
if (location.search === '?card') root.render(<Card />)
else {
  window.seek = (seconds) =>
    flushSync(() => root.render(<Film time={seconds} />))
  window.seek(0)
  window.filmLength = length
}
document.body.dataset.ready = 'true'
