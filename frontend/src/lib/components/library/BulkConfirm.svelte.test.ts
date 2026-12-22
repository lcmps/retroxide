import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { BulkPreview } from '#lib/api/types.js';

const client = vi.hoisted(() => ({
	previewSelection: vi.fn(),
	runBulkAction: vi.fn(),
	downloadSelection: vi.fn()
}));
vi.mock('#lib/api/client.js', () => client);

import { choose, shown } from '#lib/test/bits.js';
import BulkConfirm from './BulkConfirm.svelte';

function preview(overrides: Partial<BulkPreview> = {}): BulkPreview {
	return { roms: 3, discs: 4, bytes: 3 * 1024 * 1024, compressible: 2, dat_names: 2, skipped: 0, ...overrides };
}

const selection = { rom_ids: ['a', 'b', 'c'] };

describe('BulkConfirm', () => {
	beforeEach(() => {
		vi.resetAllMocks();
	});

	it('describes the selection, runs the action and reports what was skipped', async () => {
		client.previewSelection.mockResolvedValue(preview());
		client.runBulkAction.mockResolvedValue({ done: 2, skipped: [{ id: 'c', code: 'already_requested' }] });
		const onfinished = vi.fn();
		render(BulkConfirm, { props: { open: true, action: 'compress', count: 3, selection, onfinished } });
		expect(await screen.findByText(/2 discs are compressed to CHD/)).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Compress' }));
		expect(await screen.findByText('Done for 2.')).toBeTruthy();
		expect(screen.getByRole('heading', { name: 'Finished' })).toBeTruthy();
		expect(screen.getByText('Skipped 1: already waiting')).toBeTruthy();
		expect(client.runBulkAction).toHaveBeenCalledWith('compress', selection);
		expect(onfinished).toHaveBeenCalledWith('compress', { done: 2, skipped: [{ id: 'c', code: 'already_requested' }] });
	});

	it('applies DAT names, and says why ROMs were left out', async () => {
		client.previewSelection.mockResolvedValue(preview());
		client.runBulkAction.mockResolvedValue({ done: 1, skipped: [{ id: 'b', code: 'not_verified' }, { id: 'c', code: 'already_named' }] });
		render(BulkConfirm, { props: { open: true, action: 'dat_name', count: 3, selection } });
		expect(await screen.findByText(/2 ROMs are renamed after the game/)).toBeTruthy();
		expect(screen.getByRole('heading', { name: 'Name 3 ROMs after their DAT games?' })).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Use DAT names' }));
		expect(await screen.findByText('Skipped 1: not verified against a DAT')).toBeTruthy();
		expect(screen.getByText('Skipped 1: already has its DAT name')).toBeTruthy();
		expect(client.runBulkAction).toHaveBeenCalledWith('dat_name', selection);
	});

	it('cannot apply DAT names when none would change', async () => {
		client.previewSelection.mockResolvedValue(preview({ dat_names: 0 }));
		render(BulkConfirm, { props: { open: true, action: 'dat_name', count: 3, selection } });
		expect(await screen.findByText(/None of the selected ROMs has a verified DAT name/)).toBeTruthy();
		expect((screen.getByRole('button', { name: 'Use DAT names' }) as HTMLButtonElement).disabled).toBe(true);
	});

	it('cannot compress when nothing can be', async () => {
		client.previewSelection.mockResolvedValue(preview({ compressible: 0 }));
		render(BulkConfirm, { props: { open: true, action: 'compress', count: 3, selection } });
		expect(await screen.findByText(/None of the selected discs can be compressed/)).toBeTruthy();
		expect((screen.getByRole('button', { name: 'Compress' }) as HTMLButtonElement).disabled).toBe(true);
	});

	it('asks for the number before deleting many', async () => {
		client.previewSelection.mockResolvedValue(preview({ roms: 21, discs: 21 }));
		client.runBulkAction.mockResolvedValue({ done: 21, skipped: [] });
		render(BulkConfirm, { props: { open: true, action: 'delete', count: 21, selection: { filter: { search: 'mario' } } } });
		const field = await screen.findByLabelText('Type 21 to confirm');
		const confirm = screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement;
		expect(confirm.disabled).toBe(true);
		await fireEvent.input(field, { target: { value: '20' } });
		expect(confirm.disabled).toBe(true);
		await fireEvent.input(field, { target: { value: '21' } });
		await waitFor(() => expect(confirm.disabled).toBe(false));
		await fireEvent.click(confirm);
		expect(await screen.findByText('Done for 21.')).toBeTruthy();
	});

	it('deletes a few without typing', async () => {
		client.previewSelection.mockResolvedValue(preview());
		render(BulkConfirm, { props: { open: true, action: 'delete', count: 3, selection } });
		await screen.findByText(/are deleted for good/);
		expect(screen.queryByLabelText(/to confirm/)).toBeNull();
		expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(false);
	});

	it('starts a download and closes', async () => {
		client.previewSelection.mockResolvedValue(preview());
		client.downloadSelection.mockResolvedValue(undefined);
		render(BulkConfirm, { props: { open: true, action: 'download', count: 3, selection } });
		expect(await screen.findByText(/3 ROMs, 4 discs, about 3 MB/)).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Download zip' }));
		await waitFor(() => expect(client.downloadSelection).toHaveBeenCalledWith(selection));
		await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
	});

	it('adds the selection to the library picked', async () => {
		const libraries = [
			{ library_id: 'lib_rpg', name: 'RPGs', rom_count: 4 },
			{ library_id: 'lib_fav', name: 'Favourites', rom_count: 2 }
		];
		client.previewSelection.mockResolvedValue(preview());
		client.runBulkAction.mockResolvedValue({ done: 3, skipped: [] });
		const onfinished = vi.fn();
		render(BulkConfirm, { props: { open: true, action: 'library_add', count: 3, selection, libraries, currentLibrary: libraries[0], onfinished } });
		expect(await screen.findByRole('heading', { name: 'Add 3 ROMs to a library?' })).toBeTruthy();
		// The library being viewed is not offered; the only other one is picked already.
		const picker = screen.getByRole('combobox', { name: 'Library' });
		expect(shown(picker)).toBe('Favourites');
		picker.focus();
		await fireEvent.keyDown(picker, { key: 'ArrowDown' });
		expect(await screen.findAllByRole('option')).toHaveLength(1);
		expect(screen.getByRole('option', { name: 'Favourites' })).toBeTruthy();
		await fireEvent.keyDown(document.activeElement ?? picker, { key: 'Escape' });
		await fireEvent.click(screen.getByRole('button', { name: 'Add' }));
		await waitFor(() => expect(client.runBulkAction).toHaveBeenCalledWith('library_add', selection, 'lib_fav'));
		expect(onfinished).toHaveBeenCalledWith('library_add', { done: 3, skipped: [] });
	});

	it('waits for a library to be picked among several, and says when there is none', async () => {
		const libraries = [
			{ library_id: 'lib_rpg', name: 'RPGs', rom_count: 4 },
			{ library_id: 'lib_fav', name: 'Favourites', rom_count: 2 }
		];
		client.previewSelection.mockResolvedValue(preview());
		const { unmount } = render(BulkConfirm, { props: { open: true, action: 'library_add', count: 3, selection, libraries } });
		const add = (await screen.findByRole('button', { name: 'Add' })) as HTMLButtonElement;
		await screen.findByText(/added to the library you pick/);
		expect(add.disabled).toBe(true);
		await choose(screen.getByRole('combobox', { name: 'Library' }), 'RPGs');
		expect(add.disabled).toBe(false);
		unmount();

		render(BulkConfirm, { props: { open: true, action: 'library_add', count: 3, selection, libraries: [] } });
		expect(await screen.findByText(/There is no library to add them to yet/)).toBeTruthy();
		expect((screen.getByRole('button', { name: 'Add' }) as HTMLButtonElement).disabled).toBe(true);
	});

	it('takes the selection out of the library being viewed', async () => {
		const library = { library_id: 'lib_fav', name: 'Favourites', rom_count: 3 };
		client.previewSelection.mockResolvedValue(preview());
		client.runBulkAction.mockResolvedValue({ done: 2, skipped: [{ id: 'c', code: 'not_in_library' }] });
		render(BulkConfirm, { props: { open: true, action: 'library_remove', count: 3, selection, libraries: [library], currentLibrary: library } });
		expect(await screen.findByRole('heading', { name: 'Remove 3 ROMs from Favourites?' })).toBeTruthy();
		await screen.findByText(/They stay in your catalog/);
		await fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
		expect(await screen.findByText('Skipped 1: not in the library')).toBeTruthy();
		expect(client.runBulkAction).toHaveBeenCalledWith('library_remove', selection, 'lib_fav');
	});
});
