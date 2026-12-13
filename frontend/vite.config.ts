import { defineConfig, type PluginOption } from 'vite'
import react, { reactCompilerPreset } from '@vitejs/plugin-react'
import babel from '@rolldown/plugin-babel'
import tailwindcss from '@tailwindcss/vite'
import wails from '@wailsio/runtime/plugins/vite'
import { VitePWA } from 'vite-plugin-pwa'
import path from 'path'

// Two build targets share this config:
// - default (wails3 dev/build → npm run dev|build, no --mode flag): the desktop
//   webview build, byte-identical behavior to the original flat config.
// - `--mode web` (npm run dev:web|build:web): the installable PWA build — the
//   Wails bindings wrappers are aliased to the local-SQLite web adapters and
//   the app is served under the GitHub Pages base path.
export default defineConfig(({ mode }) => {
  const isWeb = mode === 'web'
  const base = isWeb ? '/app-finance/' : '/'
  return {
    base,
    server: {
      host: '127.0.0.1',
      port: Number(process.env.WAILS_VITE_PORT) || 9245,
      strictPort: true,
      // The web engine raw-imports the backend's .sql migrations, which live
      // outside the Vite root.
      ...(isWeb ? { fs: { allow: [path.resolve(import.meta.dirname,'..')] } } : {}),
    },
    plugins: [
      react(),
      // React Compiler (auto-memoization): plugin-react v6 dropped its inline
      // Babel, so the compiler runs through rolldown's Babel plugin, after react().
      babel({ presets: [reactCompilerPreset()] }),
      tailwindcss(),
      // Applies the saved light/dark theme before the first paint (public/theme-init.js).
      // A blocking same-origin script, not inline: the web CSP allows only 'self'.
      // injectTo 'head' lands after the CSP meta, which is head-prepended.
      // data-target tells the script whether it runs in the desktop window.
      {
        name: 'theme-init',
        transformIndexHtml(html) {
          return {
            html: html.replace('<html lang="es">', `<html lang="es" data-target="${isWeb ? 'web' : 'desktop'}">`),
            tags: [{ tag: 'script', attrs: { src: `${base}theme-init.js` }, injectTo: 'head' as const }],
          }
        },
      } satisfies PluginOption,
      ...(isWeb
        ? [
            // Content-Security-Policy for the PWA build. GitHub Pages cannot send
            // headers, so it is a <meta> (which ignores frame-ancestors, report-to
            // and sandbox: accepted gap). The app shows third-party text (bank
            // descriptors, PDF contents): if any of it ever became markup, only
            // same-origin scripts could run. 'wasm-unsafe-eval' lets sqlite-wasm
            // compile its module; style 'unsafe-inline' covers React style={…}
            // attributes (progress bars). Build only: the dev server injects
            // inline scripts for hot reload.
            {
              name: 'web-csp',
              apply: 'build',
              transformIndexHtml() {
                const csp = [
                  "default-src 'self'",
                  "script-src 'self' 'wasm-unsafe-eval'",
                  "worker-src 'self' blob:",
                  "style-src 'self' 'unsafe-inline'",
                  "img-src 'self' data: blob:",
                  "font-src 'self' data:",
                  // mindicador.cl: UF values for fixed expenses priced in UF (lib/uf.ts).
                  "connect-src 'self' blob: data: https://mindicador.cl",
                  "manifest-src 'self'",
                  "object-src 'none'",
                  "base-uri 'self'",
                  "form-action 'self'",
                ].join('; ')
                return [
                  { tag: 'meta', attrs: { 'http-equiv': 'Content-Security-Policy', content: csp }, injectTo: 'head-prepend' as const },
                ]
              },
            } satisfies PluginOption,
            // iOS reads its own tags (not the manifest) for Add to Home Screen.
            {
              name: 'ios-pwa-meta',
              transformIndexHtml() {
                return [
                  { tag: 'link', attrs: { rel: 'apple-touch-icon', href: '/app-finance/apple-touch-icon.png' }, injectTo: 'head' as const },
                  { tag: 'meta', attrs: { name: 'apple-mobile-web-app-capable', content: 'yes' }, injectTo: 'head' as const },
                  // Standard name (Chromium deprecates the apple- one); iOS still reads the above.
                  { tag: 'meta', attrs: { name: 'mobile-web-app-capable', content: 'yes' }, injectTo: 'head' as const },
                  // 'default': an opaque bar whose text follows the system, legible
                  // with either app theme. iOS fixes it at launch and ignores later
                  // changes; 'black-translucent' always draws white text (unreadable
                  // over the light theme).
                  { tag: 'meta', attrs: { name: 'apple-mobile-web-app-status-bar-style', content: 'default' }, injectTo: 'head' as const },
                  { tag: 'meta', attrs: { name: 'apple-mobile-web-app-title', content: 'App Finance' }, injectTo: 'head' as const },
                  // Canvas token in sRGB for the browser chrome; lib/theme.ts rewrites
                  // it to the resolved theme at startup and on every change.
                  { tag: 'meta', attrs: { name: 'theme-color', content: '#0b0f18' }, injectTo: 'head' as const },
                ]
              },
            } satisfies PluginOption,
            VitePWA({
              // 'prompt': a new deploy waits for the user's "Actualizar" (see
              // src/lib/pwaUpdate.ts) instead of swapping files under an open
              // page; main.tsx registers the worker, so no script is injected.
              registerType: 'prompt',
              injectRegister: false,
              manifest: {
                name: 'App Finance',
                short_name: 'App Finance',
                description: 'Tus cuentas mes a mes',
                lang: 'es',
                start_url: '/app-finance/',
                scope: '/app-finance/',
                display: 'standalone',
                background_color: '#0b0f18',
                theme_color: '#0b0f18',
                icons: [
                  { src: 'icons/icon-192.png', sizes: '192x192', type: 'image/png' },
                  { src: 'icons/icon-512.png', sizes: '512x512', type: 'image/png' },
                  { src: 'icons/icon-512-maskable.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
                ],
              },
              workbox: {
                // mjs: pdf.js ships its worker as .mjs (statement import must work offline).
                globPatterns: ['**/*.{js,mjs,css,html,svg,png,ico,wasm,woff2}'],
                // Inter's non-latin subsets load only for text that needs them
                // (unicode-range); offline they fall back to the system font.
                globIgnores: ['**/inter-cyrillic*', '**/inter-greek*', '**/inter-vietnamese*'],
                // sqlite3.wasm outgrows workbox's default 2 MB precache limit.
                maximumFileSizeToCacheInBytes: 8 * 1024 * 1024,
              },
            }) as PluginOption,
          ]
        : [wails('./bindings')]),
    ],
    resolve: {
      alias: [
        ...(isWeb
          ? [
              { find: '@/services/finance', replacement: path.resolve(import.meta.dirname,'./src/services/web/finance.ts') },
              { find: '@/services/users', replacement: path.resolve(import.meta.dirname,'./src/services/web/users.ts') },
              { find: '@/services/settings', replacement: path.resolve(import.meta.dirname,'./src/services/web/settings.ts') },
              { find: '@/services/diagnostics', replacement: path.resolve(import.meta.dirname,'./src/services/web/diagnostics.ts') },
              { find: '@/services/reports', replacement: path.resolve(import.meta.dirname,'./src/services/web/reports.ts') },
              { find: '@/services/mailsync', replacement: path.resolve(import.meta.dirname,'./src/services/web/mailsync.ts') },
              { find: '@/services/updates', replacement: path.resolve(import.meta.dirname,'./src/services/web/updates.ts') },
            ]
          : []),
        { find: '@', replacement: path.resolve(import.meta.dirname,'./src') },
      ],
    },
    define: {
      'import.meta.env.VITE_TARGET': JSON.stringify(isWeb ? 'web' : 'desktop'),
    },
    ...(isWeb
      ? {
          worker: { format: 'es' as const },
          optimizeDeps: { exclude: ['@sqlite.org/sqlite-wasm'] },
        }
      : {}),
  }
})
