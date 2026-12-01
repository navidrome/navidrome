// @vitest-environment node
import { readFileSync } from 'node:fs'
import path from 'node:path'

import config from './vite.config'

// Exercise the plugin transform directly; a full Vite build is too expensive for a unit test.
async function buildIndexHtml() {
  const plugins = config.plugins.flat(Infinity)
  const mainPlugin = plugins.find(
    (plugin) => plugin?.name === 'vite-plugin-pwa',
  )
  const buildPlugin = plugins.find(
    (plugin) => plugin?.name === 'vite-plugin-pwa:build',
  )

  await mainPlugin.configResolved({
    root: process.cwd(),
    base: './',
    command: 'build',
    mode: 'production',
    publicDir: path.resolve(process.cwd(), 'public'),
    build: {
      outDir: 'build',
      assetsDir: 'assets',
      sourcemap: true,
      target: 'modules',
      minify: 'esbuild',
      ssr: false,
    },
  })

  const html = readFileSync('index.html', 'utf8')
  return buildPlugin.transformIndexHtml.handler(html)
}

describe('index.html PWA manifest', () => {
  it('contains exactly one relative manifest link after the build transform', async () => {
    const html = await buildIndexHtml()
    const manifestLinks = html.match(/<link rel="manifest"[^>]*>/g) || []

    expect(manifestLinks).toHaveLength(1)
    expect(manifestLinks[0]).toContain('href="./manifest.webmanifest"')
  })
})
