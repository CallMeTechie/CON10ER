import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { paraglideVitePlugin } from '@inlang/paraglide-js';
import { defineConfig } from 'vite';

// The web interface is a single-page app embedded into con10er-server.
// During development `vite dev` proxies API calls to a locally running server.
const apiTarget = process.env.CON10ER_API_URL ?? 'http://localhost:8080';

export default defineConfig({
	plugins: [
		// i18n: messages/{de,en}.json are compiled to typed functions in src/lib/paraglide.
		// No URL routing: the locale comes from localStorage, then the browser language.
		paraglideVitePlugin({
			project: './project.inlang',
			outdir: './src/lib/paraglide',
			strategy: ['localStorage', 'preferredLanguage', 'baseLocale'],
			emitTsDeclarations: true
		}),
		tailwindcss(),
		sveltekit({
			compilerOptions: {
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			adapter: adapter({ pages: 'build', assets: 'build', fallback: 'index.html' }),
			// Delivered as <meta> CSP with hashes for SvelteKit's inline bootstrap script.
			// frame-ancestors is set as an HTTP header by the Go server.
			csp: {
				mode: 'hash',
				directives: {
					'default-src': ['self'],
					'script-src': ['self'],
					'style-src': ['self'],
					// Svelte and SvelteKit set a few style attributes (e.g. the route announcer).
					'style-src-attr': ['unsafe-inline'],
					'img-src': ['self', 'data:'],
					'font-src': ['self'],
					'connect-src': ['self'],
					'base-uri': ['self'],
					'form-action': ['self'],
					'object-src': ['none']
				}
			}
		})
	],
	build: {
		// Keep fonts and images as files so the CSP needs no data: URIs for them.
		assetsInlineLimit: 0
	},
	server: {
		proxy: {
			'/api': { target: apiTarget, changeOrigin: false, ws: true },
			'/healthz': apiTarget,
			'/readyz': apiTarget
		}
	}
});
