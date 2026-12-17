import { describe, expect, it } from 'vitest';

import { parseAuditPage, parseBulkDownloadToken, parseBulkPreview, parseBulkResult, parseCancelOutcome, parseJobsPage, parseJobsSummary, parseRomListResponse, parseSessionResponse, parseUploadAcceptedResponse, parseWebhook, parseWebhookDeliveryPage, parseWebhookList, parseWebhookTestResult, parseCompleteness, parseDatListing, parseMissingPage, parseLibraries } from './schemas';

describe('parseSessionResponse', () => {
	it('rejects a session payload without a refresh token', () => {
		expect(() =>
			parseSessionResponse({
				access_token: 'access-token',
				token_type: 'Bearer',
				expires_in: 900
			})
		).toThrow('Invalid session response');
	});

	it('parses a valid session payload', () => {
		expect(
			parseSessionResponse({
				access_token: 'access-token',
				refresh_token: 'refresh-token',
				token_type: 'Bearer',
				expires_in: 900
			})
		).toEqual({
			access_token: 'access-token',
			refresh_token: 'refresh-token',
			token_type: 'Bearer',
			expires_in: 900
		});
	});
});

describe('parseRomListResponse', () => {
	it('rejects ROM entries with missing metadata', () => {
		expect(() => parseRomListResponse({ item: [{ rom_id: 'rom_1' }], next_cursor: null })).toThrow(
			'Invalid ROM list response'
		);
	});
});

describe('parseRomListResponse disc_count', () => {
	const row = { rom_id: 'rom_1', title: 'Game', platform: 'psx', platform_name: 'PlayStation', sha256: 'abc' };

	it('keeps disc_count from the ROM list', () => {
		const parsed = parseRomListResponse({ item: [{ ...row, disc_count: 3 }], next_cursor: null });
		expect(parsed.item[0].disc_count).toBe(3);
	});

	it('treats a missing disc_count as one disc', () => {
		const parsed = parseRomListResponse({ item: [row], next_cursor: null });
		expect(parsed.item[0].disc_count).toBe(1);
	});
});

describe('parseUploadAcceptedResponse', () => {
	it('accepts the processing response', () => {
		expect(parseUploadAcceptedResponse({ upload_id: 'upl-1', status: 'processing' })).toEqual({
			upload_id: 'upl-1', status: 'processing'
		});
	});
});
describe('parseRomListResponse total', () => {
	const row = { rom_id: 'rom_1', title: 'Game', platform: 'psx', platform_name: 'PlayStation', sha256: 'abc' };

	it('keeps the total the first page carries, and null without one', () => {
		expect(parseRomListResponse({ item: [row], next_cursor: null, total: 7 }).total).toBe(7);
		expect(parseRomListResponse({ item: [row], next_cursor: null }).total).toBeNull();
		expect(parseRomListResponse({ item: [row], next_cursor: null, total: 'many' }).total).toBeNull();
	});
});

describe('parseAuditPage', () => {
	const event = {
		id: 7,
		at: '2026-12-15T09:00:00Z',
		actor_kind: 'user',
		actor_id: 'usr_1',
		actor_name: 'alice@example.com',
		action: 'rom.deleted',
		target_type: 'rom',
		target_id: 'rom_1',
		details: { platform: 'snes' }
	};

	it('parses a page of events', () => {
		expect(parseAuditPage({ items: [event], next_cursor: '7' })).toEqual({ items: [event], next_cursor: '7' });
		expect(parseAuditPage({ items: [], next_cursor: null })).toEqual({ items: [], next_cursor: null });
	});

	it('rejects malformed pages and events', () => {
		expect(() => parseAuditPage({ items: [event] })).toThrow('Invalid audit log response');
		expect(() => parseAuditPage({ items: [{ ...event, actor_kind: 'robot' }], next_cursor: null })).toThrow('Invalid audit log response');
		expect(() => parseAuditPage({ items: [{ ...event, id: '7' }], next_cursor: null })).toThrow('Invalid audit log response');
		expect(() => parseAuditPage({ items: [{ ...event, details: 'text' }], next_cursor: null })).toThrow('Invalid audit log response');
		expect(() => parseAuditPage({ items: [{ ...event, ip: 42 }], next_cursor: null })).toThrow('Invalid audit log response');
	});
});

describe('jobs responses', () => {
	const zero = { identify: 0, scrape: 0, compress: 0, other: 0 };

	it('parses a summary with every state and kind', () => {
		const summary = { queued: { ...zero, scrape: 2 }, running: zero, failed: zero };
		expect(parseJobsSummary(summary).queued.scrape).toBe(2);
		expect(() => parseJobsSummary({ queued: zero, running: zero })).toThrow('Invalid jobs summary');
		expect(() => parseJobsSummary({ queued: { ...zero, other: -1 }, running: zero, failed: zero })).toThrow('Invalid jobs summary');
	});

	it('parses a page of items and rejects malformed ones', () => {
		const item = { id: 'dl:4', kind: 'scrape', state: 'failed', attempt: 3, reason: 'down', failed_at: '2026-12-15T09:00:00Z' };
		expect(parseJobsPage({ items: [item], next_cursor: null }).items[0]).toEqual(item);
		expect(() => parseJobsPage({ items: [{ ...item, kind: 'mine' }], next_cursor: null })).toThrow('Invalid jobs response');
		expect(() => parseJobsPage({ items: [{ ...item, percent: '40' }], next_cursor: null })).toThrow('Invalid jobs response');
		expect(() => parseJobsPage({ items: [item] })).toThrow('Invalid jobs response');
	});

	it('reads a cancel outcome', () => {
		expect(parseCancelOutcome({ outcome: 'cancelling' })).toBe('cancelling');
		expect(() => parseCancelOutcome({ outcome: 'maybe' })).toThrow('Invalid cancel response');
	});
});

describe('bulk responses', () => {
	it('parses what an action did and rejects unknown reasons', () => {
		const result = { done: 2, skipped: [{ id: 'rom_1', code: 'not_found' }] };
		expect(parseBulkResult(result)).toEqual(result);
		expect(() => parseBulkResult({ done: 2, skipped: [{ id: 'rom_1', code: 'exploded' }] })).toThrow('Invalid bulk response');
		expect(() => parseBulkResult({ done: -1, skipped: [] })).toThrow('Invalid bulk response');
	});

	it('parses a preview and a download token', () => {
		const preview = { roms: 2, discs: 3, bytes: 1024, compressible: 1, dat_names: 1, skipped: 0 };
		expect(parseBulkPreview(preview)).toEqual(preview);
		// An older server leaves dat_names out.
		const { dat_names: _, ...older } = preview;
		expect(parseBulkPreview(older).dat_names).toBe(0);
		expect(() => parseBulkPreview({ ...preview, bytes: '1 KB' })).toThrow('Invalid bulk preview');
		expect(parseBulkDownloadToken({ token: 'abc.def', expires_at: '2026-12-15T12:00:00Z' })).toBe('abc.def');
		expect(() => parseBulkDownloadToken({ token: '' })).toThrow('Invalid download token');
	});
});

describe('webhook parsers', () => {
	const webhook = {
		id: 'whk_1', name: 'Phone', format: 'ntfy', host: 'ntfy.example.com', events: ['storage.low_space'], enabled: true,
		has_token: true, readable: true, last_delivery: { status: 'failed', at: '2026-12-16T09:00:00Z' },
		created_at: '2026-12-16T08:00:00Z', updated_at: '2026-12-16T08:00:00Z'
	};

	it('reads webhooks and refuses unknown formats', () => {
		expect(parseWebhookList({ items: [webhook] })[0].last_delivery?.status).toBe('failed');
		expect(parseWebhook({ ...webhook, last_delivery: null, signing_secret: 'whsec_x' }).signing_secret).toBe('whsec_x');
		expect(() => parseWebhook({ ...webhook, format: 'slack' })).toThrow();
		expect(() => parseWebhook({ ...webhook, events: 'all' })).toThrow();
		expect(() => parseWebhookList({})).toThrow();
	});

	it('reads deliveries and test results', () => {
		const page = parseWebhookDeliveryPage({
			items: [{ id: 3, event: 'job.failed', status: 'pending', attempt: 2, last_status: 503, last_error: 'down', created_at: '2026-12-16T09:00:00Z', delivered_at: null, next_at: '2026-12-16T09:04:00Z' }],
			next_cursor: null
		});
		expect(page.items[0].next_at).toBe('2026-12-16T09:04:00Z');
		expect(() => parseWebhookDeliveryPage({ items: [{ id: '3' }], next_cursor: null })).toThrow();
		expect(parseWebhookTestResult({ ok: false, status: 404, error: '404 Not Found' }).status).toBe(404);
		expect(() => parseWebhookTestResult({ status: 200 })).toThrow();
	});
});

describe('DAT responses', () => {
	const dat = { name: 'Sony - PlayStation', version: '1', source: 'libretro', tracks: 'first' };

	it('reads a ROM listing with its verification, ignoring an unknown status', () => {
		const base = { rom_id: 'r', title: 'T', platform: 'gb', sha256: 'x' };
		const parsed = parseRomListResponse({ item: [{ ...base, verification: 'mismatch' }, { ...base, rom_id: 's', verification: 'odd' }], next_cursor: null });
		expect(parsed.item.map((rom) => rom.verification)).toEqual(['mismatch', null]);
	});

	it('reads completeness and the missing list', () => {
		expect(parseCompleteness({ items: [{ platform: 'psx', platform_name: 'PlayStation', owned: 1, total: 2, dat }] })[0].dat.tracks).toBe('first');
		expect(() => parseCompleteness({ items: [{ platform: 'psx', owned: -1, total: 2, dat }] })).toThrow();
		const page = parseMissingPage({
			platform: 'psx', dat, next_cursor: null,
			items: [{ title: 'Beta', discs: 2, missing_discs: [2], games: [{ name: 'Beta (Disc 2)', regions: ['USA'], flags: ['prototype', 'newflag'], disc: 2 }] }]
		});
		expect(page.items[0]).toEqual({ title: 'Beta', discs: 2, missing_discs: [2], games: [{ name: 'Beta (Disc 2)', regions: ['USA'], flags: ['prototype'], disc: 2 }] });
		expect(() => parseMissingPage({ platform: 'psx', dat, items: [] })).toThrow();
	});

	it('reads the DAT list', () => {
		const listing = parseDatListing({
			items: [{ id: 1, platform: 'nes', platform_name: '', source: 'upload', kind: 'other', name: 'NES', version: '', state: 'failed', error: 'cut short', games: 0, entries: 0, tracks: 'all', imported_at: null, updated_at: 'x' }],
			missing: [{ platform: 'switch', platform_name: 'Switch', libretro: false }],
			download: false
		});
		expect(listing.items[0].platform_name).toBe('nes');
		expect(listing.items[0].error).toBe('cut short');
		expect(listing.missing[0].libretro).toBe(false);
		expect(() => parseDatListing({ items: [], missing: [] })).toThrow();
	});
});

describe('parseLibraries', () => {
	it('reads libraries, counting none for a server without counts', () => {
		expect(parseLibraries([{ library_id: 'lib_a', name: 'A', rom_count: 3 }, { library_id: 'lib_b', name: 'B' }])).toEqual([
			{ library_id: 'lib_a', name: 'A', rom_count: 3 },
			{ library_id: 'lib_b', name: 'B', rom_count: 0 }
		]);
		expect(() => parseLibraries({})).toThrow();
		expect(() => parseLibraries([{ name: 'no id' }])).toThrow();
	});
});
