import type { AuditEvent, BulkPreview, BulkResult, BulkSkipCode, AuditPage, CancelOutcome, JobItem, JobKind, JobsPage, JobState, JobsSummary, RomListResponse, SessionResponse, UploadAcceptedResponse, Webhook, WebhookDelivery, WebhookDeliveryPage, WebhookTestResult, StorageHistoryPoint, StorageSnapshot, StorageVolume, DuplicateDiscCopy, DuplicateDiscs, MergedDuplicates, DatFile, DatFlag, DatListing, DatStatus, DatSummary, MissingPage, PlatformCompleteness, Library } from './types';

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
		return { rom_id: rom.rom_id, title: rom.title, platform: rom.platform, platform_name: platformName, sha256: rom.sha256, cover_art_url: (rom.cover_art_url as string | null | undefined) ?? null, cover_thumb_url: (rom.cover_thumb_url as string | null | undefined) ?? null, disc_count: typeof rom.disc_count === 'number' && rom.disc_count >= 1 ? rom.disc_count : 1, verification: isDatStatus(rom.verification) ? rom.verification : null };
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

export const JOB_STATES: readonly JobState[] = ['queued', 'running', 'failed'];
export const JOB_KINDS: readonly JobKind[] = ['identify', 'scrape', 'compress', 'other'];

export function parseJobsSummary(value: unknown): JobsSummary {
	const payload = asRecord(value);
	const summary = {} as JobsSummary;
	for (const state of JOB_STATES) {
		const counts = asRecord(payload?.[state]);
		if (!counts) throw new Error('Invalid jobs summary');
		summary[state] = {} as Record<JobKind, number>;
		for (const kind of JOB_KINDS) {
			const count = counts[kind];
			if (typeof count !== 'number' || !Number.isInteger(count) || count < 0) throw new Error('Invalid jobs summary');
			summary[state][kind] = count;
		}
	}
	return summary;
}

export function parseJobsPage(value: unknown): JobsPage {
	const payload = asRecord(value);
	if (!payload || !Array.isArray(payload.items) || !(typeof payload.next_cursor === 'string' || payload.next_cursor === null)) {
		throw new Error('Invalid jobs response');
	}
	const items = payload.items.map((entry): JobItem => {
		const item = asRecord(entry);
		if (
			!item ||
			typeof item.id !== 'string' ||
			!(JOB_KINDS as readonly unknown[]).includes(item.kind) ||
			!(JOB_STATES as readonly unknown[]).includes(item.state) ||
			typeof item.attempt !== 'number' ||
			![item.rom_id, item.rom_title, item.platform, item.filename, item.uploader, item.reason, item.enqueued_at, item.failed_at].every(optionalString) ||
			!(item.percent === undefined || typeof item.percent === 'number')
		) {
			throw new Error('Invalid jobs response');
		}
		return item as JobItem;
	});
	return { items, next_cursor: payload.next_cursor };
}

const CANCEL_OUTCOMES: readonly CancelOutcome[] = ['cancelled', 'cancelling', 'completed'];

export function parseCancelOutcome(value: unknown): CancelOutcome {
	const outcome = asRecord(value)?.outcome;
	if (!(CANCEL_OUTCOMES as readonly unknown[]).includes(outcome)) throw new Error('Invalid cancel response');
	return outcome as CancelOutcome;
}

export function parseCount(value: unknown): number {
	const count = asRecord(value)?.count;
	if (typeof count !== 'number' || !Number.isInteger(count) || count < 0) throw new Error('Invalid count response');
	return count;
}

const BULK_SKIP_CODES: readonly BulkSkipCode[] = ['not_found', 'not_compressible', 'already_requested', 'not_in_library', 'not_verified', 'already_named', 'failed'];

function isCount(value: unknown): value is number {
	return typeof value === 'number' && Number.isInteger(value) && value >= 0;
}

export function parseBulkResult(value: unknown): BulkResult {
	const payload = asRecord(value);
	if (!payload || !isCount(payload.done) || !Array.isArray(payload.skipped)) throw new Error('Invalid bulk response');
	const skipped = payload.skipped.map((entry) => {
		const item = asRecord(entry);
		if (!item || typeof item.id !== 'string' || !(BULK_SKIP_CODES as readonly unknown[]).includes(item.code)) {
			throw new Error('Invalid bulk response');
		}
		return { id: item.id, code: item.code as BulkSkipCode };
	});
	return { done: payload.done, skipped };
}

export function parseBulkPreview(value: unknown): BulkPreview {
	const payload = asRecord(value);
	if (!payload || ![payload.roms, payload.discs, payload.bytes, payload.compressible, payload.skipped].every(isCount)) {
		throw new Error('Invalid bulk preview');
	}
	// Servers before DAT names leave it out.
	const datNames = isCount(payload.dat_names) ? payload.dat_names : 0;
	return {
		roms: payload.roms as number,
		discs: payload.discs as number,
		bytes: payload.bytes as number,
		compressible: payload.compressible as number,
		dat_names: datNames,
		skipped: payload.skipped as number
	};
}

export function parseBulkDownloadToken(value: unknown): string {
	const token = asRecord(value)?.token;
	if (typeof token !== 'string' || token === '') throw new Error('Invalid download token');
	return token;
}

export const WEBHOOK_FORMATS = ['generic', 'discord', 'ntfy', 'gotify'] as const;
const DELIVERY_STATUSES = ['pending', 'delivered', 'failed'] as const;

function isStringArray(value: unknown): value is string[] {
	return Array.isArray(value) && value.every((entry) => typeof entry === 'string');
}

export function parseWebhook(value: unknown): Webhook {
	const item = asRecord(value);
	const last = item ? item.last_delivery : undefined;
	const lastRecord = asRecord(last);
	if (
		!item ||
		![item.id, item.name, item.host, item.created_at, item.updated_at].every((field) => typeof field === 'string') ||
		!(WEBHOOK_FORMATS as readonly unknown[]).includes(item.format) ||
		!isStringArray(item.events) ||
		![item.enabled, item.has_token, item.readable].every((field) => typeof field === 'boolean') ||
		!(last === null || (lastRecord && (DELIVERY_STATUSES as readonly unknown[]).includes(lastRecord.status) && typeof lastRecord.at === 'string')) ||
		!optionalString(item.signing_secret)
	) {
		throw new Error('Invalid webhook response');
	}
	return item as Webhook;
}

export function parseWebhookList(value: unknown): Webhook[] {
	const payload = asRecord(value);
	if (!payload || !Array.isArray(payload.items)) {
		throw new Error('Invalid webhook response');
	}
	return payload.items.map(parseWebhook);
}

export function parseWebhookDeliveryPage(value: unknown): WebhookDeliveryPage {
	const payload = asRecord(value);
	if (!payload || !Array.isArray(payload.items) || !(typeof payload.next_cursor === 'string' || payload.next_cursor === null)) {
		throw new Error('Invalid deliveries response');
	}
	const items = payload.items.map((entry): WebhookDelivery => {
		const item = asRecord(entry);
		if (
			!item ||
			typeof item.id !== 'number' ||
			typeof item.event !== 'string' ||
			!(DELIVERY_STATUSES as readonly unknown[]).includes(item.status) ||
			typeof item.attempt !== 'number' ||
			!(item.last_status === null || typeof item.last_status === 'number') ||
			![item.subject, item.last_error].every(optionalString) ||
			typeof item.created_at !== 'string' ||
			![item.delivered_at, item.next_at].every((field) => field === null || typeof field === 'string')
		) {
			throw new Error('Invalid deliveries response');
		}
		return item as WebhookDelivery;
	});
	return { items, next_cursor: payload.next_cursor };
}

export function parseWebhookTestResult(value: unknown): WebhookTestResult {
	const payload = asRecord(value);
	if (!payload || typeof payload.ok !== 'boolean' || !(payload.status === undefined || typeof payload.status === 'number') || !optionalString(payload.error)) {
		throw new Error('Invalid webhook test response');
	}
	return payload as WebhookTestResult;
}

const VOLUME_STATES = ['active', 'draining', 'retired'] as const;

function isByteCount(value: unknown): value is number {
	return typeof value === 'number' && Number.isFinite(value);
}

function parseStorageVolume(value: unknown): StorageVolume {
	const item = asRecord(value);
	const drain = item ? asRecord(item.drain) : null;
	if (
		!item ||
		![item.id, item.name, item.path].every((field) => typeof field === 'string') ||
		![item.main, item.online, item.measured].every((field) => typeof field === 'boolean') ||
		!(VOLUME_STATES as readonly unknown[]).includes(item.state) ||
		typeof item.position !== 'number' ||
		!optionalString(item.reason) ||
		![
			item.total_bytes,
			item.free_bytes,
			item.reserve_bytes,
			item.system_reserve_bytes,
			item.room_bytes,
			item.rom_bytes,
			item.image_bytes,
			item.other_bytes,
			item.files
		].every(isByteCount) ||
		!(item.measured_at === null || typeof item.measured_at === 'string') ||
		!(
			item.drain === null ||
			(drain &&
				[drain.moved, drain.moved_bytes, drain.left, drain.left_bytes, drain.failed].every(isByteCount) &&
				typeof drain.done === 'boolean' &&
				optionalString(drain.paused) &&
				optionalString(drain.last_error))
		)
	) {
		throw new Error('Invalid storage response');
	}
	return item as StorageVolume;
}

export function parseStorageSnapshot(value: unknown): StorageSnapshot {
	const payload = asRecord(value);
	if (
		!payload ||
		!Array.isArray(payload.volumes) ||
		!Array.isArray(payload.platforms) ||
		!(payload.room_for_new_files === null || isByteCount(payload.room_for_new_files))
	) {
		throw new Error('Invalid storage response');
	}
	const platforms = payload.platforms.map((entry) => {
		const item = asRecord(entry);
		if (!item || typeof item.platform !== 'string' || typeof item.name !== 'string' || !isByteCount(item.bytes) || !isByteCount(item.files)) {
			throw new Error('Invalid storage response');
		}
		return { platform: item.platform, name: item.name, bytes: item.bytes, files: item.files };
	});
	return { volumes: payload.volumes.map(parseStorageVolume), platforms, room_for_new_files: payload.room_for_new_files };
}

export function parseStorageHistory(value: unknown): StorageHistoryPoint[] {
	const payload = asRecord(value);
	if (!payload || !Array.isArray(payload.items)) {
		throw new Error('Invalid storage history response');
	}
	return payload.items.map((entry) => {
		const item = asRecord(entry);
		if (
			!item ||
			typeof item.day !== 'string' ||
			typeof item.volume_id !== 'string' ||
			![item.total_bytes, item.free_bytes, item.rom_bytes, item.image_bytes, item.other_bytes].every(isByteCount)
		) {
			throw new Error('Invalid storage history response');
		}
		return item as StorageHistoryPoint;
	});
}

function parseDuplicateCopy(value: unknown): DuplicateDiscCopy {
	const copy = asRecord(value);
	if (
		!copy ||
		typeof copy.rom_file_id !== 'string' ||
		typeof copy.format !== 'string' ||
		!isByteCount(copy.size) ||
		!Array.isArray(copy.titles) ||
		!copy.titles.every((title) => typeof title === 'string')
	) {
		throw new Error('Invalid duplicate discs response');
	}
	return { rom_file_id: copy.rom_file_id, format: copy.format, size: copy.size, titles: copy.titles as string[] };
}

export function parseDuplicateDiscs(value: unknown): DuplicateDiscs {
	const payload = asRecord(value);
	if (!payload || !Array.isArray(payload.items) || !isByteCount(payload.freeable_bytes)) {
		throw new Error('Invalid duplicate discs response');
	}
	return {
		freeable_bytes: payload.freeable_bytes,
		items: payload.items.map((entry) => {
			const item = asRecord(entry);
			if (!item || typeof item.mergeable !== 'boolean') {
				throw new Error('Invalid duplicate discs response');
			}
			return { keep: parseDuplicateCopy(item.keep), drop: parseDuplicateCopy(item.drop), mergeable: item.mergeable };
		})
	};
}

export function parseMergedDuplicates(value: unknown): MergedDuplicates {
	const payload = asRecord(value);
	if (!payload || typeof payload.merged !== 'number' || !isByteCount(payload.freed_bytes)) {
		throw new Error('Invalid merge response');
	}
	return { merged: payload.merged, freed_bytes: payload.freed_bytes };
}

const DAT_STATUSES: readonly string[] = ['verified', 'mismatch', 'unknown', 'no_dat', 'unsupported', 'pending'];
const DAT_FLAGS: readonly string[] = ['bad', 'unlicensed', 'aftermarket', 'pirate', 'prototype', 'beta', 'demo', 'sample', 'hack'];

export function isDatStatus(value: unknown): value is DatStatus {
	return typeof value === 'string' && DAT_STATUSES.includes(value);
}

/** Known flags only, so a newer server's flag is left out rather than shown raw. */
function datFlags(value: unknown): DatFlag[] {
	return Array.isArray(value) ? (value.filter((flag) => typeof flag === 'string' && DAT_FLAGS.includes(flag)) as DatFlag[]) : [];
}

function parseDatSummary(value: unknown, error: string): DatSummary {
	const item = asRecord(value);
	if (!item || typeof item.name !== 'string' || typeof item.version !== 'string' || typeof item.source !== 'string') {
		throw new Error(error);
	}
	return { name: item.name, version: item.version, source: item.source === 'upload' ? 'upload' : 'libretro', tracks: item.tracks === 'first' ? 'first' : 'all' };
}

export function parseDatListing(value: unknown): DatListing {
	const payload = asRecord(value);
	if (!payload || !Array.isArray(payload.items) || !Array.isArray(payload.missing) || typeof payload.download !== 'boolean') {
		throw new Error('Invalid DAT list response');
	}
	const items = payload.items.map((entry) => {
		const item = asRecord(entry);
		if (
			!item ||
			typeof item.id !== 'number' ||
			typeof item.platform !== 'string' ||
			typeof item.name !== 'string' ||
			typeof item.state !== 'string' ||
			!isCount(item.games) ||
			!isCount(item.entries)
		) {
			throw new Error('Invalid DAT list response');
		}
		return {
			...(item as DatFile),
			platform_name: typeof item.platform_name === 'string' && item.platform_name ? item.platform_name : item.platform
		};
	});
	const missing = payload.missing.map((entry) => {
		const item = asRecord(entry);
		if (!item || typeof item.platform !== 'string') throw new Error('Invalid DAT list response');
		return { platform: item.platform, platform_name: typeof item.platform_name === 'string' ? item.platform_name : item.platform, libretro: item.libretro === true };
	});
	return { items, missing, download: payload.download };
}

export function parseDatFile(value: unknown): DatFile {
	return parseDatListing({ items: [value], missing: [], download: true }).items[0];
}

export function parseCompleteness(value: unknown): PlatformCompleteness[] {
	const payload = asRecord(value);
	if (!payload || !Array.isArray(payload.items)) throw new Error('Invalid completeness response');
	return payload.items.map((entry) => {
		const item = asRecord(entry);
		if (!item || typeof item.platform !== 'string' || !isCount(item.owned) || !isCount(item.total)) {
			throw new Error('Invalid completeness response');
		}
		return {
			platform: item.platform,
			platform_name: typeof item.platform_name === 'string' && item.platform_name ? item.platform_name : item.platform,
			owned: item.owned,
			total: item.total,
			dat: parseDatSummary(item.dat, 'Invalid completeness response')
		};
	});
}

export function parseMissingPage(value: unknown): MissingPage {
	const payload = asRecord(value);
	if (!payload || typeof payload.platform !== 'string' || !Array.isArray(payload.items) || !(typeof payload.next_cursor === 'string' || payload.next_cursor === null)) {
		throw new Error('Invalid missing games response');
	}
	const items = payload.items.map((entry) => {
		const item = asRecord(entry);
		if (!item || typeof item.title !== 'string' || !Array.isArray(item.games)) throw new Error('Invalid missing games response');
		const games = item.games.map((gameEntry) => {
			const game = asRecord(gameEntry);
			if (!game || typeof game.name !== 'string') throw new Error('Invalid missing games response');
			return {
				name: game.name,
				regions: Array.isArray(game.regions) ? game.regions.filter((region): region is string => typeof region === 'string') : [],
				flags: datFlags(game.flags),
				...(typeof game.disc === 'number' && game.disc > 0 ? { disc: game.disc } : {})
			};
		});
		return {
			title: item.title,
			...(typeof item.discs === 'number' && item.discs > 0 ? { discs: item.discs } : {}),
			...(Array.isArray(item.missing_discs) ? { missing_discs: item.missing_discs.filter((disc): disc is number => typeof disc === 'number') } : {}),
			games
		};
	});
	return { platform: payload.platform, dat: parseDatSummary(payload.dat, 'Invalid missing games response'), items, next_cursor: payload.next_cursor };
}

export function parseLibrary(value: unknown): Library {
	const payload = asRecord(value);
	if (!payload || typeof payload.library_id !== 'string' || typeof payload.name !== 'string') throw new Error('Invalid library response');
	// Servers before counts leave rom_count out.
	return { library_id: payload.library_id, name: payload.name, rom_count: isCount(payload.rom_count) ? payload.rom_count : 0 };
}

export function parseLibraries(value: unknown): Library[] {
	if (!Array.isArray(value)) throw new Error('Invalid libraries response');
	return value.map(parseLibrary);
}
