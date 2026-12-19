import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('$app/env', () => ({ browser: true }));

import { createDownloadLink, getRom, hasStoredSession, logoutSession, mergeRom, persistStoredSession, removeDisc, reorderDiscs, requestChdRepair, requestCompression, splitDisc, uploadRom } from './client';

function jsonResponse(payload: unknown, status = 200): Response {
	return new Response(JSON.stringify(payload), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

describe('authenticated API requests', () => {
	beforeEach(() => {
		const values = new Map<string, string>();
		vi.stubGlobal('sessionStorage', {
			getItem: (key: string) => values.get(key) ?? null,
			setItem: (key: string, value: string) => values.set(key, value),
			removeItem: (key: string) => values.delete(key)
		});
		vi.stubGlobal('window', new EventTarget());
		vi.restoreAllMocks();
	});

	it('shares one refresh between concurrent unauthorized requests', async () => {
		persistStoredSession({
			access_token: 'old-access',
			refresh_token: 'old-refresh',
			token_type: 'Bearer',
			expires_in: 900
		});

		let refreshCalls = 0;
		const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
			const url = String(input);
			const authorization = new Headers(init?.headers).get('Authorization');
			if (url.endsWith('/session/refresh')) {
				refreshCalls += 1;
				await new Promise((resolve) => setTimeout(resolve, 10));
				return jsonResponse({
					access_token: 'new-access',
					refresh_token: 'new-refresh',
					token_type: 'Bearer',
					expires_in: 900
				});
			}
			if (authorization === 'Bearer old-access') return jsonResponse({}, 401);
			if (authorization === 'Bearer new-access') {
				return jsonResponse({ rom_id: url.split('/').at(-1), title: 'Game' });
			}
			return jsonResponse({}, 401);
		});
		vi.stubGlobal('fetch', fetchMock);

		await Promise.all([getRom('rom-1'), getRom('rom-2')]);

		expect(refreshCalls).toBe(1);
		expect(fetchMock).toHaveBeenCalledTimes(5);
	});

	it('refreshes once and retries download link requests', async () => {
		persistStoredSession({ access_token: 'old-access', refresh_token: 'old-refresh', token_type: 'Bearer', expires_in: 900 });
		let refreshCalls = 0;
		const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
			const authorization = new Headers(init?.headers).get('Authorization');
			if (String(input).endsWith('/session/refresh')) {
				refreshCalls++;
				return jsonResponse({ access_token: 'new-access', refresh_token: 'new-refresh', token_type: 'Bearer', expires_in: 900 });
			}
			if (authorization === 'Bearer old-access') return jsonResponse({}, 401);
			expect(String(input)).toBe('/api/v1/rom/rom-1/download-link');
			expect(init?.method).toBe('POST');
			return jsonResponse({ url: '/api/v1/download?token=signed', filename: 'Super Mario Bros.nes', expires_in: 60 });
		});
		vi.stubGlobal('fetch', fetchMock);

		const link = await createDownloadLink('rom-1');

		expect(refreshCalls).toBe(1);
		expect(new URL(link.url).pathname + new URL(link.url).search).toBe('/api/v1/download?token=signed');
		expect(link.filename).toBe('Super Mario Bros.nes');
		expect(link.expiresIn).toBe(60);
	});

	it('revokes the server session and always clears local credentials', async () => {
		persistStoredSession({ access_token: 'access', refresh_token: 'refresh', token_type: 'Bearer', expires_in: 900 });
		const fetchMock = vi.fn<typeof fetch>(async () => new Response(null, { status: 204 }));
		vi.stubGlobal('fetch', fetchMock);

		await logoutSession();

		expect(fetchMock).toHaveBeenCalledWith('/api/v1/session', expect.objectContaining({ method: 'DELETE' }));
		expect(hasStoredSession()).toBe(false);
	});

	it('clears local credentials when server-side logout fails', async () => {
		persistStoredSession({ access_token: 'access', refresh_token: 'refresh', token_type: 'Bearer', expires_in: 900 });
		vi.stubGlobal('fetch', vi.fn<typeof fetch>(async () => jsonResponse({ code: 'internal_error', message: 'failure' }, 500)));

		await expect(logoutSession()).rejects.toThrow();
		expect(hasStoredSession()).toBe(false);
	});

	it('refreshes and retries XHR uploads without losing progress reporting', async () => {
		persistStoredSession({ access_token: 'old-access', refresh_token: 'old-refresh', token_type: 'Bearer', expires_in: 900 });
		const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse({ access_token: 'new-access', refresh_token: 'new-refresh', token_type: 'Bearer', expires_in: 900 }));
		vi.stubGlobal('fetch', fetchMock);
		let sendCount = 0;
		class FakeXMLHttpRequest extends EventTarget {
			upload = new EventTarget();
			status = 0;
			responseText = '';
			responseType = '';
			private headers = new Map<string, string>();
			open(): void {}
			setRequestHeader(name: string, value: string): void { this.headers.set(name, value); }
			send(): void {
				sendCount++;
				this.upload.dispatchEvent(Object.assign(new Event('progress'), { lengthComputable: true, loaded: 50, total: 100 }));
				if (sendCount === 1) {
					this.status = 401;
					this.responseText = JSON.stringify({ code: 'unauthorized', message: 'unauthorized' });
				} else {
					expect(this.headers.get('Authorization')).toBe('Bearer new-access');
					this.status = 202;
					this.responseText = JSON.stringify({ upload_id: 'upl-1', status: 'processing' });
				}
				this.dispatchEvent(new Event('load'));
			}
		}
		vi.stubGlobal('XMLHttpRequest', FakeXMLHttpRequest);
		const progressHandler = vi.fn();
		const result = await uploadRom(new File(['rom'], 'game.sfc'), progressHandler);

		expect(sendCount).toBe(2);
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(result.upload_id).toBe('upl-1');
		expect(progressHandler).toHaveBeenCalled();
	});
});

describe('proactive session refresh', () => {
	beforeEach(() => {
		const values = new Map<string, string>();
		vi.stubGlobal('sessionStorage', {
			getItem: (key: string) => values.get(key) ?? null,
			setItem: (key: string, value: string) => values.set(key, value),
			removeItem: (key: string) => values.delete(key)
		});
		vi.stubGlobal('window', new EventTarget());
		vi.restoreAllMocks();
	});

	it('refreshes a nearly expired token before the request instead of after a 401', async () => {
		persistStoredSession({ access_token: 'expiring', refresh_token: 'refresh', token_type: 'Bearer', expires_in: 30 });
		const authorizations: (string | null)[] = [];
		const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
			if (String(input).endsWith('/session/refresh')) {
				return jsonResponse({ access_token: 'fresh', refresh_token: 'refresh-2', token_type: 'Bearer', expires_in: 3600 });
			}
			authorizations.push(new Headers(init?.headers).get('Authorization'));
			return jsonResponse({ rom_id: 'rom-1' });
		});
		vi.stubGlobal('fetch', fetchMock);

		await getRom('rom-1');

		expect(authorizations).toEqual(['Bearer fresh']);
		expect(fetchMock).toHaveBeenCalledTimes(2);
	});

	it('does not refresh a token with plenty of lifetime left', async () => {
		persistStoredSession({ access_token: 'valid', refresh_token: 'refresh', token_type: 'Bearer', expires_in: 3600 });
		const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse({ rom_id: 'rom-1' }));
		vi.stubGlobal('fetch', fetchMock);

		await getRom('rom-1');

		expect(fetchMock).toHaveBeenCalledTimes(1);
	});

	it('adds disc to the download link only when given', async () => {
		persistStoredSession({ access_token: 'access', refresh_token: 'refresh', token_type: 'Bearer', expires_in: 900 });
		const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse({ url: '/api/v1/download?token=t', filename: 'a.chd', expires_in: 60 }));
		vi.stubGlobal('fetch', fetchMock);

		await createDownloadLink('rom-1', 'chd');
		await createDownloadLink('rom-1', 'chd', 2);
		await createDownloadLink('rom-1', 'all');

		expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual([
			'/api/v1/rom/rom-1/download-link?format=chd',
			'/api/v1/rom/rom-1/download-link?format=chd&disc=2',
			'/api/v1/rom/rom-1/download-link?format=all'
		]);
	});

	it('adds disc to the compress request only when given', async () => {
		persistStoredSession({ access_token: 'access', refresh_token: 'refresh', token_type: 'Bearer', expires_in: 900 });
		const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse({}));
		vi.stubGlobal('fetch', fetchMock);

		await requestCompression('rom-1');
		await requestCompression('rom-1', 3);

		expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual(['/api/v1/rom/rom-1/compress', '/api/v1/rom/rom-1/compress?disc=3']);
	});
	it('asks for a CHD repair, naming the disc only when given', async () => {
		persistStoredSession({ access_token: 'access', refresh_token: 'refresh', token_type: 'Bearer', expires_in: 900 });
		const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse({}));
		vi.stubGlobal('fetch', fetchMock);

		await requestChdRepair('rom-1');
		await requestChdRepair('rom-1', 2);

		expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual(['/api/v1/rom/rom-1/repair', '/api/v1/rom/rom-1/repair?disc=2']);
	});
	describe('disc management', () => {
		function stubDiscRequests() {
			persistStoredSession({ access_token: 'access', refresh_token: 'refresh', token_type: 'Bearer', expires_in: 900 });
			const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse({ rom_id: 'rom-1' }));
			vi.stubGlobal('fetch', fetchMock);
			return fetchMock;
		}

		it('merges with the source ROM in the body', async () => {
			const fetchMock = stubDiscRequests();

			await mergeRom('rom-1', 'rom-2');

			const [input, init] = fetchMock.mock.calls[0];
			expect(String(input)).toBe('/api/v1/rom/rom-1/merge');
			expect(init?.method).toBe('POST');
			expect(JSON.parse(String(init?.body))).toEqual({ source_rom_id: 'rom-2' });
		});

		it('splits by disc number', async () => {
			const fetchMock = stubDiscRequests();

			await splitDisc('rom-1', 2);

			const [input, init] = fetchMock.mock.calls[0];
			expect(String(input)).toBe('/api/v1/rom/rom-1/discs/2/split');
			expect(init?.method).toBe('POST');
		});

		it('reorders with every file ID', async () => {
			const fetchMock = stubDiscRequests();

			await reorderDiscs('rom-1', ['f2', 'f1']);

			const [input, init] = fetchMock.mock.calls[0];
			expect(String(input)).toBe('/api/v1/rom/rom-1/discs/order');
			expect(init?.method).toBe('PUT');
			expect(JSON.parse(String(init?.body))).toEqual({ rom_file_ids: ['f2', 'f1'] });
		});

		it('removes by disc number', async () => {
			const fetchMock = stubDiscRequests();

			await removeDisc('rom-1', 3, 'file/3');

			const [input, init] = fetchMock.mock.calls[0];
			expect(String(input)).toBe('/api/v1/rom/rom-1/discs/3?rom_file_id=file%2F3');
			expect(init?.method).toBe('DELETE');
		});
	});
});

describe('staying signed in', () => {
	const session = { access_token: 'access', refresh_token: 'refresh', token_type: 'Bearer', expires_in: 900 };
	let tabStore: Map<string, string>;
	let deviceStore: Map<string, string>;
	const storage = (values: Map<string, string>) => ({
		getItem: (key: string) => values.get(key) ?? null,
		setItem: (key: string, value: string) => void values.set(key, value),
		removeItem: (key: string) => void values.delete(key)
	});

	beforeEach(() => {
		tabStore = new Map();
		deviceStore = new Map();
		vi.stubGlobal('sessionStorage', storage(tabStore));
		vi.stubGlobal('localStorage', storage(deviceStore));
		vi.stubGlobal('window', new EventTarget());
		vi.restoreAllMocks();
	});

	it('keeps a remembered session when the tab closes', () => {
		persistStoredSession(session, { remember: true });
		expect(tabStore.size).toBe(0);
		tabStore.clear(); // a new tab
		expect(hasStoredSession()).toBe(true);
	});

	it('keeps a refreshed session where it was', () => {
		persistStoredSession(session, { remember: true });
		persistStoredSession({ ...session, access_token: 'refreshed' });
		expect(tabStore.size).toBe(0);
		expect(deviceStore.get('retroxide.session')).toContain('refreshed');
	});

	it('leaves nothing on the device after signing in without remembering', () => {
		persistStoredSession(session, { remember: true });
		persistStoredSession(session, { remember: false });
		expect(deviceStore.size).toBe(0);
		expect(hasStoredSession()).toBe(true);
	});

	it('forgets the session in both places on logout', async () => {
		persistStoredSession(session, { remember: true });
		vi.stubGlobal('fetch', vi.fn<typeof fetch>(async () => new Response(null, { status: 204 })));
		await logoutSession();
		expect(deviceStore.size).toBe(0);
		expect(tabStore.size).toBe(0);
		expect(hasStoredSession()).toBe(false);
	});

	it('leaves another tab’s remembered session alone when this tab-only session refreshes', async () => {
		deviceStore.set('retroxide.session', JSON.stringify({ access_token: 'b-access', refresh_token: 'b-refresh', expiresAt: Date.now() + 3_600_000 }));
		tabStore.set('retroxide.session', JSON.stringify({ access_token: 'a-access', refresh_token: 'a-refresh', expiresAt: Date.now() + 10_000 })); // this tab, near expiry
		const fetchMock = vi.fn<typeof fetch>(async (input) =>
			String(input).endsWith('/session/refresh')
				? jsonResponse({ access_token: 'a-new', refresh_token: 'a-refresh-2', token_type: 'Bearer', expires_in: 900 })
				: jsonResponse({ rom_id: 'rom-1' })
		);
		vi.stubGlobal('fetch', fetchMock);
		await getRom('rom-1');
		expect(tabStore.get('retroxide.session')).toContain('a-new');
		expect(deviceStore.get('retroxide.session')).toContain('b-refresh');
	});

	it('expiring this tab-only session does not sign out a remembered tab', async () => {
		deviceStore.set('retroxide.session', JSON.stringify({ access_token: 'b-access', refresh_token: 'b-refresh', expiresAt: Date.now() + 3_600_000 }));
		tabStore.set('retroxide.session', JSON.stringify({ access_token: 'a-access', refresh_token: 'a-refresh', expiresAt: Date.now() + 3_600_000 }));
		vi.stubGlobal('fetch', vi.fn<typeof fetch>(async () => new Response(null, { status: 401 })));
		await expect(getRom('rom-1')).rejects.toBeTruthy();
		expect(tabStore.size).toBe(0);
		expect(deviceStore.get('retroxide.session')).toContain('b-refresh');
	});

	it('uses the token another tab just refreshed instead of replaying the old one', async () => {
		persistStoredSession({ ...session, expires_in: 10 }, { remember: true });
		// While this tab waits for the lock, another tab rotates the shared token.
		vi.stubGlobal('navigator', {
			locks: {
				request: async (_name: string, callback: () => Promise<unknown>) => {
					deviceStore.set('retroxide.session', JSON.stringify({ access_token: 'other-access', refresh_token: 'other-refresh', expiresAt: Date.now() + 900_000 }));
					return callback();
				}
			}
		});
		const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse({ rom_id: 'rom-1' }));
		vi.stubGlobal('fetch', fetchMock);
		await getRom('rom-1');
		expect(fetchMock.mock.calls.some(([input]) => String(input).endsWith('/session/refresh'))).toBe(false);
		expect(new Headers(fetchMock.mock.calls[0][1]?.headers).get('Authorization')).toBe('Bearer other-access');
	});
});
