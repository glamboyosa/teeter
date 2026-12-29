import { useLayoutEffect, useRef, useState } from 'react'

const stretches = [50, 75, 100, 125, 150]
const measured = new Map<string, number[]>()

/** Width of the text per pixel of type size, at each stretch. */
const measure = (text: string): number[] => {
  const known = measured.get(text)
  if (known) return known
  const probe = document.createElement('span')
  probe.textContent = text
  probe.className = 'display'
  probe.style.cssText =
    'position:absolute;visibility:hidden;white-space:pre;font-size:100px'
  document.body.append(probe)
  const widths = stretches.map((stretch) => {
    probe.style.fontStretch = `${stretch}%`
    return probe.getBoundingClientRect().width / 100
  })
  probe.remove()
  measured.set(text, widths)
  return widths
}

/** Finds the largest stretch that fits, and shrinks the type if none does. */
const fit = (text: string, width: number, height: number) => {
  const widths = measure(text)
  const narrowest = widths[0] ?? 1
  const size = Math.min(height, width / narrowest)
  const room = width / size
  let stretch = 50
  for (let i = 1; i < widths.length; i++) {
    const from = widths[i - 1] ?? 0
    const to = widths[i] ?? 0
    if (room < from) break
    stretch = 25 + i * 25 + 25 * Math.min(1, (room - from) / (to - from))
  }
  return { fontSize: size, fontStretch: `${Math.floor(stretch)}%` }
}

/** One line of display type, stretched to fill its box. */
export const Stretched = ({
  text,
  height,
  className,
}: {
  text: string
  height: number
  className?: string
}) => {
  const box = useRef<HTMLSpanElement>(null)
  const [style, setStyle] = useState<{
    fontSize: number
    fontStretch: string
  }>()

  useLayoutEffect(() => {
    const element = box.current
    if (!element) return
    const update = () => setStyle(fit(text, element.clientWidth * 0.98, height))
    const observer = new ResizeObserver(update)
    observer.observe(element)
    return () => observer.disconnect()
  }, [text, height])

  return (
    <span ref={box} className={className}>
      <span className="block display whitespace-pre" style={style}>
        {text}
      </span>
    </span>
  )
}

/** Resolves when the display face can be measured. */
export const displayFace = () =>
  document.fonts.load('850 20px "Anybody Variable"')
