import { useState } from 'react'

/** Copies text, and gives the button a label that says how it went. */
export const useCopy = (text: string, label: string) => {
  const [result, setResult] = useState<string | null>(null)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text)
      setResult('Copied')
    } catch {
      setResult('Your browser blocked copying')
    }
    setTimeout(() => setResult(null), 1600)
  }
  return { copy, label: result ?? label }
}
