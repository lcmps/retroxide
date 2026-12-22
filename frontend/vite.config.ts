import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig, loadEnv } from 'vite';

export default defineConfig(({ mode }) => {
	const env = loadEnv(mode, '.', '');
	const apiProxyTarget = env.VITE_API_PROXY_TARGET ?? 'http://127.0.0.1:3000';

	return {
		plugins: [
			sveltekit({
				compilerOptions: {
					// Force runes mode for the project, except for libraries. Can be removed in svelte 6.
					runes: ({ filename }) =>
						filename.split(/[/\\]/).includes('node_modules') ? undefined : true
				},
				// Hash mode pins the inline bootstrap script in the static pages' CSP <meta>.
				// frame-ancestors cannot be set via <meta>; the Go server sends it as a header.
				csp: {
					mode: 'hash',
					directives: {
						'default-src': ['self'],
						'script-src': ['self'],
						// bits-ui/floating-ui position popovers with inline style attributes.
						'style-src': ['self', 'unsafe-inline'],
						// Cover art and downloads are fetched with the bearer token, then shown via blob: URLs.
						'img-src': ['self', 'blob:', 'data:'],
						'font-src': ['self'],
						'connect-src': ['self'],
						'object-src': ['none'],
						'base-uri': ['self'],
						'form-action': ['self']
					}
				},
				// Output lands in the Go package that embeds it into the single binary.
				adapter: adapter({
					pages: '../interface/web/dist',
					assets: '../interface/web/dist',
					fallback: 'index.html',
					precompress: true
				})
			})
		],
		build: {
			// Fonts always ship as files: the CSP allows fonts only from 'self', so a small font
			// subset that Vite would otherwise inline as a data: URI is blocked by the browser.
			assetsInlineLimit: (file) => (/\.(woff2?|ttf|otf|eot)$/i.test(file) ? false : undefined)
		},
		// Components render in jsdom (the "client" project, *.svelte.test.ts); everything else
		// runs in Node. The browser condition picks Svelte's client runtime for component tests.
		test: {
			projects: [
				{
					extends: true,
					test: {
						name: 'client',
						environment: 'jsdom',
						// One jsdom per worker, each test file still in its own context.
						pool: 'vmThreads',
						include: ['src/**/*.svelte.{test,spec}.ts'],
						// Unmounts every rendered component after each test.
						setupFiles: ['@testing-library/svelte/vitest', './src/lib/test/setup.ts']
					},
					resolve: { conditions: ['browser'] }
				},
				{
					extends: true,
					test: {
						name: 'server',
						environment: 'node',
						include: ['src/**/*.{test,spec}.ts'],
						exclude: ['src/**/*.svelte.{test,spec}.ts', 'node_modules/**']
					}
				}
			]
		},
		server: {
			proxy: {
				'/api': {
					target: apiProxyTarget,
					changeOrigin: true
				},
				'/health': {
					target: apiProxyTarget,
					changeOrigin: true
				}
			}
		}
	};
});
