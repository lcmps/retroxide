import type { StorageSnapshot, StorageVolume } from '#lib/api/types.js';

export const GIB = 1024 ** 3;

export function volume(overrides: Partial<StorageVolume> = {}): StorageVolume {
	return {
		id: 'main', name: 'Main', path: '/srv/retroxide', main: true, position: 0, state: 'active', online: true, measured: true,
		total_bytes: 100 * GIB, free_bytes: 40 * GIB, reserve_bytes: 10 * GIB, system_reserve_bytes: 0, room_bytes: 30 * GIB,
		rom_bytes: 50 * GIB, image_bytes: 2 * GIB, other_bytes: 8 * GIB, files: 3, measured_at: '2026-12-16T09:00:00Z', drain: null,
		...overrides
	};
}

export function snapshot(volumes: StorageVolume[] = [volume()]): StorageSnapshot {
	return { volumes, platforms: [{ platform: 'snes', name: 'Super Nintendo', bytes: 50 * GIB, files: 3 }], room_for_new_files: 30 * GIB };
}
