import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { VitePWA } from 'vite-plugin-pwa'
import path from 'path'

// Dev-server API target. Override with SFPANEL_DEV_API when the local panel
// serves HTTPS (server.tls.enabled).
const devApiTarget = process.env.SFPANEL_DEV_API || 'http://localhost:3628'

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    VitePWA({
      // autoUpdate (with skipWaiting/clientsClaim below) so a new service
      // worker takes over on the next load instead of waiting for a prompt the
      // app never surfaces — that wait is what left upgraded panels serving a
      // stale precached shell pointing at chunk hashes that no longer exist.
      registerType: 'autoUpdate',
      // The hand-written public/manifest.json (correct name/icons/theme, linked
      // from index.html) is the source of truth. Disable the plugin's generated
      // manifest.webmanifest, which otherwise ships a bogus second manifest
      // (name "web", Vue-green theme, no icons).
      manifest: false,
      workbox: {
        maximumFileSizeToCacheInBytes: 5 * 1024 * 1024,
        // No fonts: the typeface is 92 slices by unicode-range (3 MB in all)
        // and a page uses a handful. Each is fetched when its glyphs are
        // drawn and kept by the HTTP cache — hashed assets are immutable.
        globPatterns: ['**/*.{css,html,ico,png,svg}', 'assets/*.js'],
        globIgnores: [
          // rolldown names the monaco chunks after their modules: editor.api2-*.js
          // since rolldown 1.1 (vite 8.1+), editor.api-*.js with monaco-editor 0.57
          '**/monaco-*.js', '**/editor.api*-*.js', '**/ts.worker-*.js', '**/css.worker-*.js',
          '**/html.worker-*.js', '**/json.worker-*.js', '**/editor.worker-*.js',
          '**/xterm-*.js', '**/lspLanguageFeatures-*.js', '**/tsMode-*.js',
          // The running board's canvas and its library (@xyflow/react): fetched
          // when the canvas is chosen, not by every visit's service worker.
          '**/RunningCanvas-*.js', '**/RunningCanvas-*.css',
          '**/cssMode-*.js', '**/htmlMode-*.js', '**/jsonMode-*.js',
          '**/abap-*.js', '**/apex-*.js', '**/azcli-*.js', '**/bat-*.js',
          '**/bicep-*.js', '**/cameligo-*.js', '**/clojure-*.js', '**/coffee-*.js',
          '**/csp-*.js', '**/cypher-*.js', '**/dart-*.js', '**/ecl-*.js',
          '**/elixir-*.js', '**/flow9-*.js', '**/freemarker2-*.js', '**/fsharp-*.js',
          '**/graphql-*.js', '**/handlebars-*.js', '**/hcl-*.js', '**/julia-*.js',
          '**/kotlin-*.js', '**/lexon-*.js', '**/liquid-*.js', '**/m3-*.js',
          '**/mdx-*.js', '**/mips-*.js', '**/msdax-*.js', '**/mysql-*.js',
          '**/objective-c-*.js', '**/pascal-*.js', '**/pascaligo-*.js',
          '**/perl-*.js', '**/pgsql-*.js', '**/pla-*.js', '**/postiats-*.js',
          '**/powerquery-*.js', '**/powershell-*.js', '**/protobuf-*.js',
          '**/pug-*.js', '**/qsharp-*.js', '**/razor-*.js', '**/redis-*.js',
          '**/redshift-*.js', '**/restructuredtext-*.js', '**/sb-*.js',
          '**/scala-*.js', '**/scheme-*.js', '**/solidity-*.js', '**/sophia-*.js',
          '**/sparql-*.js', '**/st-*.js', '**/swift-*.js', '**/systemverilog-*.js',
          '**/tcl-*.js', '**/twig-*.js', '**/typespec-*.js', '**/vb-*.js',
          '**/wgsl-*.js',
        ],
        navigateFallback: '/index.html',
        runtimeCaching: [],
        skipWaiting: true,
        clientsClaim: true,
      },
    }),
  ],
  build: {
    chunkSizeWarningLimit: 1000,
    rollupOptions: {
      output: {
        // Function form (rather than object form) is required by vite 8's
        // narrower TypeScript types and works identically in vite 7 — keeping
        // the same chunk groupings as before.
        manualChunks(id: string) {
          if (!id.includes('node_modules')) return undefined
          if (
            id.includes('node_modules/react/') ||
            id.includes('node_modules/react-dom/') ||
            id.includes('node_modules/react-router-dom/') ||
            id.includes('node_modules/react-router/')
          ) {
            return 'react-vendor'
          }
          if (
            id.includes('node_modules/class-variance-authority/') ||
            id.includes('node_modules/clsx/') ||
            id.includes('node_modules/tailwind-merge/')
          ) {
            return 'ui-vendor'
          }
          if (id.includes('node_modules/@xterm/')) return 'xterm'
          if (
            id.includes('node_modules/i18next/') ||
            id.includes('node_modules/react-i18next/') ||
            id.includes('node_modules/i18next-browser-languagedetector/')
          ) {
            return 'i18n'
          }
          if (id.includes('node_modules/uplot/')) return 'uplot'
          // monaco-editor / @monaco-editor are intentionally NOT manual-chunked:
          // forcing them into a named 'monaco' chunk made rolldown co-locate a
          // shared symbol there that the eager entry needed, statically pulling
          // the 3.6 MB editor into first paint. Left to default chunking they
          // ride the lazy Files/DockerStacks chunks that actually import them.
          return undefined
        },
      },
    },
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  server: {
    port: 5173,
    proxy: {
      // The dev API can be either plain HTTP or HTTPS depending on whether the
      // local panel has server.tls enabled, so make the target switchable
      // instead of hardcoding one. `SFPANEL_DEV_API=https://localhost:3628 npm
      // run dev` points the proxy at a TLS panel; `secure: false` is what lets
      // it accept the locally-issued certificate without installing the CA
      // into Node's trust store just to run the dev server.
      '/api': {
        target: devApiTarget,
        changeOrigin: true,
        secure: false,
      },
      '/ws': {
        target: devApiTarget.replace(/^http/, 'ws'),
        ws: true,
        secure: false,
      },
    },
  },
})
