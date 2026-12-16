import { describe, expect, it } from 'vitest';
import type { StorageVolume } from '#lib/api/types.js';
import { drainStatus, reserveBytes, reserveText, topPlatforms, trend, volumeSegments } from './storage.js';

const english = (_key: string, fallback: string, values?: Record<string, string | number>) =>
	fallback.replace(/\{(\w+)\}/g, (_, name: string) => String(values?.[name] ?? ''));

const GIB = 1024 ** 3;

function volume(overrides: Partial<StorageVolume> = {}): StorageVolume {
	return {
		id: 'main', name: 'Main', path: '/srv', main: true, position: 0, state: 'active', online: true, measured: true,
		total_bytes: 100 * GIB, free_bytes: 40 * GIB, reserve_bytes: 10 * GIB, system_reserve_bytes: 0,
		room_bytes: 30 * GIB, rom_bytes: 50 * GIB, image_bytes: 2 * GIB, other_bytes: 8 * GIB, files: 3,
		measured_at: null, drain: null, ...overrides
	};
}

describe('storage helpers', () => {
	it('splits a volume into segments that make up its size', () => {
		const segments = volumeSegments(volume());
		expect(segments.map((segment) => segment.kind)).toEqual(['rom', 'image', 'other', 'free', 'reserve']);
		expect(segments.reduce((sum, segment) => sum + segment.bytes, 0)).toBe(100 * GIB);
		expect(segments[3].bytes).toBe(30 * GIB);
		expect(segments[4].bytes).toBe(10 * GIB);
	});

	it('keeps no more free than there is', () => {
		const segments = volumeSegments(volume({ free_bytes: 4 * GIB, system_reserve_bytes: GIB }));
		expect(segments[3].bytes).toBe(0);
		expect(segments[4].bytes).toBe(4 * GIB);
	});

	it('adds up each day across volumes', () => {
		const day = (d: string, id: string, total: number, free: number) => ({
			day: d, volume_id: id, total_bytes: total, free_bytes: free, rom_bytes: 0, image_bytes: 0, other_bytes: 0
		});
		expect(trend([day('2026-12-02', 'main', 10, 4), day('2026-12-01', 'main', 10, 5), day('2026-12-02', 'vol_1', 20, 20)])).toEqual([
			{ day: '2026-12-01', used: 5, total: 10 },
			{ day: '2026-12-02', used: 6, total: 30 }
		]);
	});

	it('folds the smallest platforms together', () => {
		const platforms = Array.from({ length: 12 }, (_, index) => ({ platform: `p${index}`, name: `P${index}`, bytes: 100 - index, files: 1 }));
		const top = topPlatforms(platforms, 10);
		expect(top).toHaveLength(10);
		expect(top[0].platform).toBe('p0');
		expect(top[9]).toEqual({ platform: '', name: 'Other platforms', bytes: 91 + 90 + 89, files: 3 });
		expect(topPlatforms(platforms.slice(0, 3))).toHaveLength(3);
	});

	it('reads a reserve in GB', () => {
		expect(reserveBytes('10')).toBe(10 * GIB);
		expect(reserveBytes('0,5')).toBe(GIB / 2);
		expect(reserveBytes('-1')).toBeNull();
		expect(reserveBytes('2000')).toBeNull();
		expect(reserveBytes('ten')).toBeNull();
		expect(reserveText(10 * GIB)).toBe('10');
	});

	it('describes a drain', () => {
		const drain = { moved: 2, moved_bytes: 0, left: 3, left_bytes: 0, failed: 0, done: false };
		expect(drainStatus(drain, english)).toBe('2 moved, 3 left.');
		expect(drainStatus({ ...drain, paused: 'no_room' }, english)).toBe('2 moved, 3 left. Waiting: the other storage has no room left.');
		expect(drainStatus({ ...drain, done: true }, english)).toContain('removed');
	});
});
