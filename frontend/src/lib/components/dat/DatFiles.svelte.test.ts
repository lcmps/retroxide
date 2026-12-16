import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiClientError } from '#lib/api/errors.js';
import type { DatFile, DatListing } from '#lib/api/types.js';

const client = vi.hoisted(() => ({
	getDatFiles: vi.fn(),
	deleteDat: vi.fn(),
	refreshDats: vi.fn(),
	uploadDat: vi.fn(),
	listPlatformCatalog: vi.fn()
}));
vi.mock('#lib/api/client.js', () => client);

import DatFiles from './DatFiles.svelte';

function datFile(overrides: Partial<DatFile> = {}): DatFile {
	return {
		id: 1, platform: 'nes', platform_name: 'NES', source: 'libretro', kind: 'no-intro', name: 'Nintendo - Nintendo Entertainment System',
		version: '2026.11.14', state: 'active', games: 6629, entries: 13296, tracks: 'all', imported_at: '2026-12-16T00:00:00Z', updated_at: '2026-12-16T00:00:00Z',
		...overrides
	};
}

function listing(items: DatFile[], overrides: Partial<DatListing> = {}): DatListing {
	return { items, missing: [{ platform: 'switch', platform_name: 'Switch', libretro: false }], download: true, ...overrides };
}

describe('DatFiles', () => {
	beforeEach(() => {
		vi.resetAllMocks();
		client.listPlatformCatalog.mockResolvedValue([{ key: 'gb', name: 'Game Boy', rom_count: 0, bios_count: 0 }]);
	});

	it('lists each DAT, a failed one with its reason, and platforms without one', async () => {
		client.getDatFiles.mockResolvedValue(listing([datFile(), datFile({ id: 2, platform: 'gb', platform_name: 'Game Boy', name: 'Nintendo - Game Boy', source: 'upload', state: 'failed', error: 'the DAT is too large' })]));
		render(DatFiles);
		expect(await screen.findByText('Nintendo - Nintendo Entertainment System')).toBeTruthy();
		expect(screen.getByText('In use')).toBeTruthy();
		expect(screen.getByText('Import failed')).toBeTruthy();
		expect(screen.getByText('the DAT is too large')).toBeTruthy();
		expect(screen.getByText(/upload one to check its ROMs/)).toBeTruthy();
		// libretro's DAT in use cannot be deleted; the failed upload can.
		expect(screen.getAllByRole('button', { name: 'Delete...' })).toHaveLength(1);
	});

	it('deletes an upload after confirming, and checks for updates', async () => {
		client.getDatFiles.mockResolvedValue(listing([datFile({ id: 5, source: 'upload' })]));
		client.deleteDat.mockResolvedValue(undefined);
		client.refreshDats.mockResolvedValue(undefined);
		render(DatFiles);
		await fireEvent.click(await screen.findByRole('button', { name: 'Delete...' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(client.deleteDat).toHaveBeenCalledWith(5));
		expect(await screen.findByText('DAT deleted.')).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Check for updates' }));
		await waitFor(() => expect(client.refreshDats).toHaveBeenCalled());
	});

	it('asks for the platform when the server cannot tell it', async () => {
		client.getDatFiles.mockResolvedValue(listing([], { download: false }));
		client.uploadDat
			.mockRejectedValueOnce(new ApiClientError({ code: 'platform_required', status: 422, message: 'choose the platform this DAT is for' }))
			.mockResolvedValueOnce(datFile({ id: 9, platform: 'gb', platform_name: 'Game Boy', source: 'upload', state: 'pending' }));
		const { container } = render(DatFiles);
		expect(await screen.findByText(/RETROXIDE_DAT_DOWNLOAD is off/)).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Check for updates' })).toBeNull();
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		const file = new File(['clrmamepro ( name "Mystery" )'], 'mystery.dat');
		await fireEvent.change(input, { target: { files: [file] } });
		await fireEvent.click(screen.getByRole('button', { name: 'Upload DAT' }));
		expect(await screen.findByText('Choose the platform this DAT is for.')).toBeTruthy();
		await screen.findByRole('option', { name: 'Game Boy' });
		await fireEvent.change(screen.getByLabelText('Platform'), { target: { value: 'gb' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Upload DAT' }));
		await waitFor(() => expect(client.uploadDat).toHaveBeenLastCalledWith(file, 'gb'));
		expect(await screen.findByText('The DAT for Game Boy is being imported.')).toBeTruthy();
	});
});
