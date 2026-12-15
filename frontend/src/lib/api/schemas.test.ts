import { describe, expect, it } from 'vitest';

import { parseAuditPage, parseRomListResponse, parseSessionResponse, parseUploadAcceptedResponse } from './schemas';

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
