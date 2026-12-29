import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig, runnerImport, type Plugin } from 'vite'

const from = (path: string) => fileURLToPath(new URL(path, import.meta.url))
const resolve = { alias: { '@': from('./src') } }

/** Puts the rendered page in index.html, and adds files kept elsewhere. */
const publish: Plugin = {
  name: 'publish',
  apply: 'build',
  async transformIndexHtml(page) {
    const { module } = await runnerImport<typeof import('./site/prerender')>(
      from('./site/prerender.tsx'),
      { configFile: false, resolve },
    )
    return page.replace(
      '<div id="root"></div>',
      () => `<div id="root">${module.html()}</div>`,
    )
  },
  generateBundle() {
    for (const [fileName, path] of [
      ['install.sh', '../install.sh'],
      ['icon.svg', './public/icon.svg'],
      ['app.png', '../docs/tower.png'],
      ['app-dark.png', '../docs/tower-dark.png'],
    ] as const) {
      this.emitFile({
        type: 'asset',
        fileName,
        source: readFileSync(from(path)),
      })
    }
  },
}

export default defineConfig({
  root: from('./site'),
  plugins: [react(), tailwindcss(), publish],
  resolve,
  build: { outDir: from('../site'), emptyOutDir: true },
})
