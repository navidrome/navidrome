import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import { VitePWA } from 'vite-plugin-pwa'

const frontendPort = parseInt(process.env.PORT) || 4533
const backend =
  process.env.CRATE_API || 'http://localhost:' + (frontendPort + 100)
const bridge = process.env.CRATE_BRIDGE || 'http://127.0.0.1:4833'

// Read only the setup flag, since the server configuration may also contain session data.
async function firstTime() {
  const response = await fetch(backend + '/app/', {
    signal: AbortSignal.timeout(4000),
  })
  const page = await response.text()
  const config = page.match(/window\.__APP_CONFIG__\s*=\s*(".*")/)
  if (!config) throw new Error('Missing Navidrome configuration')
  return JSON.parse(JSON.parse(config[1])).firstTime === true
}

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [
    react(),
    {
      // In development Vite serves the HTML without Go's template renderer.
      name: 'navidrome-dev-config',
      apply: 'serve',
      async transformIndexHtml(html) {
        const setup = process.env.CRATE_API && (await firstTime())
        return html
          .replace(
            '{{ .AppConfig }}',
            setup ? '\'{"firstTime":true}\'' : "'{}'",
          )
          .replace('{{ .ShareInfo }}', "'null'")
      },
    },
    VitePWA({
      manifest: manifest(),
      strategies: 'injectManifest',
      srcDir: 'src',
      filename: 'sw.js',
      injectManifest: {
        maximumFileSizeToCacheInBytes: 3 * 1024 * 1024, // 3 MiB
        // index.html is rendered per-user by the server, so a precached copy
        // would pin one user's config (and auth payload) across logins
        globIgnores: ['index.html'],
      },
      devOptions: {
        enabled: true,
      },
    }),
  ],
  optimizeDeps: { include: ['workbox-window'] },
  server: {
    host: true,
    port: frontendPort,
    proxy: {
      '/crate/': bridge,
      '^/(auth|api|rest|backgrounds)/.*': backend,
    },
  },
  base: './',
  define: {
    // JSONForms and other libraries use process.env
    'process.env': JSON.stringify({}),
  },
  build: {
    outDir: 'build',
    sourcemap: true,
  },
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: './src/setupTests.js',
    css: true,
    reporters: ['verbose'],
    // reporters: ['default', 'hanging-process'],
    coverage: {
      reporter: ['text', 'json', 'html'],
      include: ['src/**/*'],
      exclude: [],
    },
  },
})

// PWA manifest
function manifest() {
  return {
    name: 'Navidrome',
    short_name: 'Navidrome',
    description:
      'Navidrome, an open source web-based music collection server and streamer',
    categories: ['music', 'entertainment'],
    display: 'standalone',
    start_url: './',
    background_color: 'white',
    theme_color: 'blue',
    icons: [
      {
        src: './android-chrome-192x192.png',
        sizes: '192x192',
        type: 'image/png',
      },
      {
        src: './android-chrome-512x512.png',
        sizes: '512x512',
        type: 'image/png',
      },
    ],
  }
}
