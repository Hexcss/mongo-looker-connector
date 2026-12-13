import { existsSync, readFileSync } from 'node:fs';
import { defineConfig } from 'vite';

// Keep the runtime and font licenses in the self-contained distribution.
// Most Radix packages share the same license text, so include it once.
const { packages } = JSON.parse(readFileSync(new URL('./package-lock.json', import.meta.url), 'utf8'));
const notices = new Map();
for (const [path, dependency] of Object.entries(packages)) {
  if (!path || dependency.dev) continue;
  const file = new URL('./' + path + '/LICENSE', import.meta.url);
  const text = readFileSync(existsSync(file) ? file : new URL('LICENSE.txt', file), 'utf8')
    .replace(/[ \t\r]+$/gm, '').trim().replaceAll('*/', '* /');
  if (!notices.has(text)) notices.set(text, []);
  notices.get(text).push(path.split('node_modules/').pop());
}
const banner = Array.from(notices, ([text, names]) => '/*! ' + names.join(', ') + '\n' + text + '\n*/').join('\n');

export default defineConfig({
  base: './',
  esbuild: { legalComments: 'eof' },
  build: {
    outDir: '../internal/console/static',
    emptyOutDir: true,
    assetsInlineLimit: 0,
    modulePreload: false,
    rollupOptions: {
      onwarn(warning, report) {
        // This app only renders in the browser. RSC directives are redundant.
        if (warning.code === 'MODULE_LEVEL_DIRECTIVE' && warning.message.includes('"use client"')) return;
        report(warning);
      },
      output: {
        banner,
        entryFileNames: 'console.js',
        assetFileNames(asset) {
          if (asset.names.includes('inter-latin-wght-normal.woff2')) return 'inter.woff2';
          if (asset.names.includes('icon.svg')) return 'mark.svg';
          return 'console.[ext]';
        }
      }
    }
  }
});
