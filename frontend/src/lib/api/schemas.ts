import type { AuditEvent, AuditPage, RomListResponse, SessionResponse, UploadAcceptedResponse } from './types';

function asRecord(value: unknown): Record<string, unknown> | null {
	return value && typeof value === 'object' && !Array.isArray(value)
		? (value as Record<string, unknown>)
		: null;
}

export function parseSessionResponse(value: unknown): SessionResponse {
	const payload = asRecord(value);

	if (
		!payload ||
		typeof payload.access_token !== 'string' ||
		typeof payload.refresh_token !== 'string' ||
		typeof payload.token_type !== 'string' ||
		typeof payload.expires_in !== 'number' ||
		!Number.isSafeInteger(payload.expires_in) ||
		payload.expires_in <= 0
	) {
		throw new Error('Invalid session response');
	}

	return {
		access_token: payload.access_token,
		refresh_token: payload.refresh_token,
		token_type: payload.token_type,
		expires_in: payload.expires_in
	};
}

export function parseRomListResponse(value: unknown): RomListResponse {
	const payload = asRecord(value);
	if (!payload || !Array.isArray(payload.item) || !(typeof payload.next_cursor === 'string' || payload.next_cursor === null)) {
		throw new Error('Invalid ROM list response');
	}

	const item = payload.item.map((entry) => {
		const rom = asRecord(entry);
		if (!rom || typeof rom.rom_id !== 'string' || typeof rom.title !== 'string' || typeof rom.platform !== 'string' || typeof rom.sha256 !== 'string') {
			throw new Error('Invalid ROM list response');
		}
		const optionalUrl = (value: unknown) => typeof value === 'string' || value === null || value === undefined;
		if (!optionalUrl(rom.cover_art_url) || !optionalUrl(rom.cover_thumb_url)) throw new Error('Invalid ROM list response');
		const platformName = typeof rom.platform_name === 'string' && rom.platform_name ? rom.platform_name : rom.platform;
		return { rom_id: rom.rom_id, title: rom.title, platform: rom.platform, platform_name: platformName, sha256: rom.sha256, cover_art_url: (rom.cover_art_url as string | null | undefined) ?? null, cover_thumb_url: (rom.cover_thumb_url as string | null | undefined) ?? null, disc_count: typeof rom.disc_count === 'number' && rom.disc_count >= 1 ? rom.disc_count : 1 };
	});

	const total = typeof payload.total === 'number' && Number.isFinite(payload.total) ? payload.total : null;
	return { item, next_cursor: payload.next_cursor, total };
}

export function parseUploadAcceptedResponse(value: unknown): UploadAcceptedResponse {
	const payload = asRecord(value);
	if (!payload || typeof payload.upload_id !== 'string' || payload.status !== 'processing') {
		throw new Error('Invalid upload response');
	}
	return { upload_id: payload.upload_id, status: 'processing' };
}

const ACTOR_KINDS = ['user', 'client', 'system', 'anonymous'] as const;

function optionalString(value: unknown): value is string | undefined {
	return value === undefined || typeof value === 'string';
}

export function parseAuditPage(value: unknown): AuditPage {
	const payload = asRecord(value);
	if (!payload || !Array.isArray(payload.items) || !(typeof payload.next_cursor === 'string' || payload.next_cursor === null)) {
		throw new Error('Invalid audit log response');
	}
	const items = payload.items.map((entry): AuditEvent => {
		const event = asRecord(entry);
		if (
			!event ||
			typeof event.id !== 'number' ||
			typeof event.at !== 'string' ||
			typeof event.action !== 'string' ||
			!(ACTOR_KINDS as readonly unknown[]).includes(event.actor_kind) ||
			![event.actor_id, event.actor_name, event.target_type, event.target_id, event.target_name, event.ip, event.request_id].every(optionalString) ||
			!(event.details === undefined || asRecord(event.details))
		) {
			throw new Error('Invalid audit log response');
		}
		return event as AuditEvent;
	});
	return { items, next_cursor: payload.next_cursor };
}
