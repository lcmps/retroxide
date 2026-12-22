import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('$app/env', () => ({ browser: true }));

import { listAuditEvents } from './admin';

function lastQuery(fetchMock: ReturnType<typeof vi.fn<typeof fetch>>): URLSearchParams {
	return new URL(String(fetchMock.mock.calls.at(-1)?.[0]), 'http://localhost').searchParams;
}

describe('audit filters', () => {
	beforeEach(() => {
		const empty = { getItem: () => null, setItem: () => {}, removeItem: () => {} };
		vi.stubGlobal('sessionStorage', empty);
		vi.stubGlobal('localStorage', empty);
		vi.stubGlobal('window', new EventTarget());
	});
	afterEach(() => vi.unstubAllGlobals());

	it('sends the browser time zone, so the server reads days and names exports as the reader’s', async () => {
		const fetchMock = vi.fn<typeof fetch>(async () => new Response(JSON.stringify({ items: [], next_cursor: null }), { headers: { 'Content-Type': 'application/json' } }));
		vi.stubGlobal('fetch', fetchMock);
		const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;

		await listAuditEvents({ from: '2026-12-01', to: '2026-12-21' });
		expect(lastQuery(fetchMock).get('tz')).toBe(zone);

		await listAuditEvents({ action: 'rom.' });
		expect(lastQuery(fetchMock).get('tz')).toBe(zone);
	});
});
