import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiClientError } from '#lib/api/errors.js';

const client = vi.hoisted(() => ({
	getStorage: vi.fn(),
	getStorageHistory: vi.fn(),
	addStorageVolume: vi.fn(),
	updateStorageVolume: vi.fn(),
	drainStorageVolume: vi.fn(),
	undrainStorageVolume: vi.fn(),
	removeStorageVolume: vi.fn(),
	getDuplicateDiscs: vi.fn(),
	mergeDuplicateDiscs: vi.fn()
}));
vi.mock('#lib/api/client.js', () => client);

import StorageCard from './StorageCard.svelte';
import { GIB, snapshot, volume } from './fixtures.js';

const nas = volume({ id: 'vol_1', name: 'NAS', path: '/mnt/nas', main: false, position: 1, files: 0, rom_bytes: 0, image_bytes: 0, other_bytes: 0 });

describe('StorageCard', () => {
	beforeEach(() => {
		vi.resetAllMocks();
		client.getStorageHistory.mockResolvedValue([]);
		client.getDuplicateDiscs.mockResolvedValue({ items: [], freeable_bytes: 0 });
	});

	it('shows the room left, each volume and the biggest platforms', async () => {
		client.getStorage.mockResolvedValue(snapshot());
		const { container } = render(StorageCard);
		expect((await screen.findByText('left for new files')).previousElementSibling?.textContent).toBe('30 GB');
		expect(container.querySelectorAll('.headline').length).toBe(1);
		expect(screen.getByRole('heading', { name: 'Main' })).toBeTruthy();
		expect(screen.getByRole('img', { name: /ROMs 50 GB, Covers & screenshots 2 GB, Other files 8 GB, Free for new files 30 GB, Kept free 10 GB/ })).toBeTruthy();
		expect(screen.getByText('Super Nintendo')).toBeTruthy();
		expect(screen.getByText(/measured its storage on two days/)).toBeTruthy();
		// One volume: nothing to reorder or empty it onto.
		expect(screen.queryByRole('button', { name: 'Empty' })).toBeNull();
		expect(screen.queryByRole('button', { name: /Move Main/ })).toBeNull();
	});

	it('adds a mounted folder', async () => {
		client.getStorage.mockResolvedValue(snapshot());
		client.addStorageVolume.mockResolvedValue(snapshot([volume(), nas]));
		render(StorageCard);
		await fireEvent.click(await screen.findByRole('button', { name: 'Add storage' }));
		await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'NAS' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add storage' }));
		expect(screen.getByText(/full path of a mounted folder/)).toBeTruthy();
		await fireEvent.input(screen.getByLabelText('Folder'), { target: { value: '/mnt/nas' } });
		await fireEvent.input(screen.getByLabelText('Keep free (GB)'), { target: { value: '5' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add storage' }));
		await waitFor(() => expect(client.addStorageVolume).toHaveBeenCalledWith({ name: 'NAS', path: '/mnt/nas', reserve_bytes: 5 * GIB }));
		expect(await screen.findByRole('heading', { name: 'NAS' })).toBeTruthy();
	});

	it("shows the server's reason when a change is refused", async () => {
		client.getStorage.mockResolvedValue(snapshot([volume(), nas]));
		client.drainStorageVolume.mockRejectedValue(
			new ApiClientError({ code: 'conflict', status: 409, message: 'another storage must be online and taking files before this one can be drained' })
		);
		render(StorageCard);
		const buttons = await screen.findAllByRole('button', { name: 'Empty' });
		await fireEvent.click(buttons[1]);
		await fireEvent.click(screen.getByRole('button', { name: 'Move files' }));
		expect((await screen.findByRole('alert')).textContent).toContain('another storage must be online');
	});

	it('moves a volume up and removes an empty one after asking', async () => {
		client.getStorage.mockResolvedValue(snapshot([volume(), nas]));
		client.updateStorageVolume.mockResolvedValue(snapshot([{ ...nas, position: 0 }, { ...volume(), position: 1 }]));
		client.removeStorageVolume.mockResolvedValue(snapshot());
		render(StorageCard);
		await fireEvent.click(await screen.findByRole('button', { name: 'Move NAS up' }));
		await waitFor(() => expect(client.updateStorageVolume).toHaveBeenCalledWith('vol_1', { position: 0 }));
		await fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Remove' }));
		await waitFor(() => expect(client.removeStorageVolume).toHaveBeenCalledWith('vol_1'));
		await waitFor(() => expect(screen.queryByRole('heading', { name: 'NAS' })).toBeNull());
	});

	it('says why a volume is offline and how far emptying has got', async () => {
		client.getStorage.mockResolvedValue(
			snapshot([
				volume(),
				{ ...nas, online: false, reason: 'no_marker', measured: false },
				{ ...nas, id: 'vol_2', name: 'USB', state: 'draining', drain: { moved: 2, moved_bytes: 0, left: 1, left_bytes: 0, failed: 0, paused: 'no_room', done: false } }
			])
		);
		render(StorageCard);
		expect(await screen.findByText(/It is not mounted/)).toBeTruthy();
		expect(screen.getByText('2 moved, 1 left. Waiting: the other storage has no room left.')).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Stop emptying' })).toBeTruthy();
	});

	it('lists discs stored twice and merges them once confirmed', async () => {
		const copy = (format: string, size: number, titles: string[]) => ({ rom_file_id: `rf_${format}`, format, size, titles });
		client.getStorage.mockResolvedValue(snapshot());
		client.getDuplicateDiscs
			.mockResolvedValueOnce({
				items: [
					{ keep: copy('chd', 2 * GIB, ['Racer']), drop: copy('iso', 4 * GIB, ['Racer (ISO)']), mergeable: true },
					{ keep: copy('chd', GIB, ['Quest']), drop: copy('tracks', 3 * GIB, []), mergeable: false }
				],
				freeable_bytes: 4 * GIB
			})
			.mockResolvedValue({ items: [], freeable_bytes: 0 });
		client.mergeDuplicateDiscs.mockResolvedValue({ merged: 1, freed_bytes: 4 * GIB });
		render(StorageCard);
		expect(await screen.findByRole('heading', { name: 'Discs stored twice' })).toBeTruthy();
		expect(screen.getByText('Racer (ISO)')).toBeTruthy();
		expect(screen.getByText('CUE/BIN')).toBeTruthy();
		expect(screen.getByText('no ROM')).toBeTruthy();
		expect(screen.getByText('one ROM uses both, kept as it is')).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: /Merge and free/ }));
		expect(client.mergeDuplicateDiscs).not.toHaveBeenCalled();
		expect(screen.getByText('Delete the second copy of 1 disc?')).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Merge' }));
		expect(await screen.findByText(/Merged 1 disc and freed/)).toBeTruthy();
		expect(client.mergeDuplicateDiscs).toHaveBeenCalledTimes(1);
		expect(screen.queryByRole('button', { name: /Merge and free/ })).toBeNull();
		expect(client.getStorage).toHaveBeenCalledTimes(2);
	});

	it('shows nothing about duplicates when there are none', async () => {
		client.getStorage.mockResolvedValue(snapshot());
		render(StorageCard);
		await screen.findByText('left for new files');
		expect(screen.queryByRole('heading', { name: 'Discs stored twice' })).toBeNull();
	});
});
