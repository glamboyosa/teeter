// Draws the film and the share picture into site/public.
// Needs ffmpeg with libx264, and a Chromium from: pnpm exec playwright-core install chromium-headless-shell
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'
import { createServer } from 'vite'

const publicDir = fileURLToPath(new URL('../public/', import.meta.url))
const ffmpeg = process.env.FFMPEG ?? 'ffmpeg'
const fps = 30
const tabs = 2

const server = await createServer({
  configFile: fileURLToPath(
    new URL('../../vite.site.config.ts', import.meta.url),
  ),
  server: { port: 0, host: '127.0.0.1' },
})
await server.listen()
const film = `${server.resolvedUrls.local[0]}film/index.html`
const browser = await chromium.launch()
const frames = await mkdtemp(join(tmpdir(), 'teeter-film-'))

const open = async (address) => {
  const page = await browser.newPage({ viewport: { width: 1200, height: 630 } })
  await page.goto(address)
  await page.locator('body[data-ready]').waitFor()
  await page.waitForTimeout(300) // block labels settle once they are measured
  return page
}

try {
  const card = await open(`${film}?card`)
  await card.screenshot({ path: join(publicDir, 'og.png') })

  if (!process.argv.includes('--card')) {
    const draw = async (first) => {
      const page = await open(film)
      const total = fps * (await page.evaluate(() => window.filmLength))
      for (let frame = first; frame < total; frame += tabs) {
        await page.evaluate((time) => window.seek(time), frame / fps)
        const picture = await page.screenshot({ type: 'jpeg', quality: 96 })
        await writeFile(
          join(frames, `${String(frame).padStart(4, '0')}.jpg`),
          picture,
        )
      }
    }
    await Promise.all(Array.from({ length: tabs }, (_, first) => draw(first)))
    const encode = spawn(
      ffmpeg,
      `-y -loglevel error -framerate ${fps} -i ${join(frames, '%04d.jpg')} -c:v libx264 -preset slow -crf 20 -pix_fmt yuv420p -movflags +faststart ${join(publicDir, 'teeter.mp4')}`.split(
        ' ',
      ),
      { stdio: 'inherit' },
    )
    const [code] = await once(encode, 'exit')
    if (code !== 0) throw new Error(`ffmpeg stopped with ${code}`)
  }
} finally {
  await browser.close()
  await server.close()
  await rm(frames, { recursive: true, force: true })
}
