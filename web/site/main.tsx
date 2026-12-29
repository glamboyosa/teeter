import { StrictMode } from 'react'
import { hydrateRoot } from 'react-dom/client'
import { displayFace } from '@/components/stretched'
import { Page } from './page'
import '@fontsource-variable/anybody/standard.css'
import '@fontsource-variable/instrument-sans/index.css'
import '@fontsource-variable/jetbrains-mono/index.css'
import './site.css'

const root = document.getElementById('root')
if (!root) throw new Error('index.html has no #root')

// Block labels are measured, so they need the real typeface first.
await displayFace()
hydrateRoot(
  root,
  <StrictMode>
    <Page />
  </StrictMode>,
)
