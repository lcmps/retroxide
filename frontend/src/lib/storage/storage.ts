import type { TranslateFunction } from '#lib/i18n/helpers.js';
import type { StorageDrain, StorageHistoryPoint, StoragePlatformUsage, StorageVolume } from '#lib/api/types.js';

export type SegmentKind = 'rom' | 'image' | 'other' | 'free' | 'reserve';

export type Segment = { kind: SegmentKind; bytes: number };

const SEGMENT_NAMES: Record<SegmentKind, string> = {
	rom: 'ROMs',
	image: 'Covers & screenshots',
	other: 'Other files',
	free: 'Free for new files',
	reserve: 'Kept free'
};

export function segmentName(kind: SegmentKind, t: TranslateFunction): string {
	return t(`storage.kinds.${kind}`, SEGMENT_NAMES[kind]);
}

/**
 * What fills a volume, left to right: its files, the space new files may use, then the space
 * kept free. Together they make up the volume's size.
 */
export function volumeSegments(volume: StorageVolume): Segment[] {
	const free = Math.max(0, volume.free_bytes);
	const kept = Math.min(free, Math.max(0, volume.reserve_bytes + volume.system_reserve_bytes));
	return [
		{ kind: 'rom', bytes: Math.max(0, volume.rom_bytes) },
		{ kind: 'image', bytes: Math.max(0, volume.image_bytes) },
		{ kind: 'other', bytes: Math.max(0, volume.other_bytes) },
		{ kind: 'free', bytes: free - kept },
		{ kind: 'reserve', bytes: kept }
	];
}

/** Used space: everything that is not free. */
export function usedBytes(volume: StorageVolume): number {
	return Math.max(0, volume.total_bytes - volume.free_bytes);
}

const OFFLINE_REASONS: Record<string, string> = {
	missing: 'Its folder is missing.',
	no_marker: 'It is not mounted: its folder does not hold this storage.',
	wrong_marker: 'Its folder holds another storage.',
	read_only: 'It cannot be written to.',
	error: 'It cannot be read.'
};

export function offlineReason(reason: string | undefined, t: TranslateFunction): string {
	const key = reason && reason in OFFLINE_REASONS ? reason : 'error';
	return t(`storage.offline.${key}`, OFFLINE_REASONS[key]);
}

const PAUSE_REASONS: Record<string, string> = {
	no_room: 'Waiting: the other storage has no room left.',
	offline: 'Waiting: a storage is offline.',
	error: 'Waiting after an error: {error}'
};

/** How far a drain has got, in words. */
export function drainStatus(drain: StorageDrain, t: TranslateFunction): string {
	if (drain.done) {
		return t('storage.drain.done', 'Every file was moved. It can be removed now.');
	}
	const progress = t('storage.drain.progress', '{moved} moved, {left} left.', { moved: drain.moved, left: drain.left });
	if (drain.paused && drain.paused in PAUSE_REASONS) {
		const pause = t(`storage.drain.paused.${drain.paused}`, PAUSE_REASONS[drain.paused], { error: drain.last_error ?? '' });
		return `${progress} ${pause}`;
	}
	return progress;
}

export type TrendPoint = { day: string; used: number; total: number };

/** Used and total space across every volume, one point per day, oldest first. */
export function trend(points: StorageHistoryPoint[]): TrendPoint[] {
	const days = new Map<string, TrendPoint>();
	for (const point of points) {
		const day = days.get(point.day) ?? { day: point.day, used: 0, total: 0 };
		day.used += Math.max(0, point.total_bytes - point.free_bytes);
		day.total += Math.max(0, point.total_bytes);
		days.set(point.day, day);
	}
	return [...days.values()].sort((a, b) => a.day.localeCompare(b.day));
}

/** The biggest platforms; the rest are folded into one entry, with an empty platform id. */
export function topPlatforms(platforms: StoragePlatformUsage[], count = 10, otherName = 'Other platforms'): StoragePlatformUsage[] {
	const sorted = [...platforms].filter((platform) => platform.bytes > 0).sort((a, b) => b.bytes - a.bytes || a.name.localeCompare(b.name));
	if (sorted.length <= count) {
		return sorted;
	}
	const rest = sorted.slice(count - 1);
	return [
		...sorted.slice(0, count - 1),
		{
			platform: '',
			name: otherName,
			bytes: rest.reduce((sum, platform) => sum + platform.bytes, 0),
			files: rest.reduce((sum, platform) => sum + platform.files, 0)
		}
	];
}

const GIB = 1024 ** 3;

/** A reserve as typed, in GB, to bytes; null when it is not a number from 0 to 1024. */
export function reserveBytes(typed: string): number | null {
	const text = typed.trim().replace(',', '.');
	if (!/^\d+(\.\d+)?$/.test(text)) {
		return null;
	}
	const gigabytes = Number(text);
	if (gigabytes > 1024) {
		return null;
	}
	return Math.round(gigabytes * GIB);
}

/** A reserve in bytes as GB, for the form. */
export function reserveText(bytes: number): string {
	return String(Math.round((bytes / GIB) * 100) / 100);
}
