import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const client = vi.hoisted(() => ({
	listLibraries: vi.fn(),
	createLibrary: vi.fn(),
	renameLibrary: vi.fn(),
	deleteLibrary: vi.fn()
}));
vi.mock('#lib/api/client.js', () => client);

import ShelvesManager from './ShelvesManager.svelte';

const favourites = { library_id: 'lib_fav', name: 'Favourites', rom_count: 1 };
const rpgs = { library_id: 'lib_rpg', name: 'RPGs', rom_count: 12 };

function names(): string[] {
	return within(screen.getByRole('list', { name: 'Shelves' }))
		.getAllByRole('link')
		.map((link) => link.textContent ?? '');
}

describe('ShelvesManager', () => {
	beforeEach(() => {
		vi.resetAllMocks();
	});

	it('lists libraries with their counts, each opening its view', async () => {
		client.listLibraries.mockResolvedValue([favourites, rpgs]);
		render(ShelvesManager);
		const link = await screen.findByRole('link', { name: 'Favourites' });
		expect(link.getAttribute('href')).toContain('/library?shelf=lib_fav');
		expect(screen.getByText('1 ROM')).toBeTruthy();
		expect(screen.getByText('12 ROMs')).toBeTruthy();
	});

	it('says how to start when there are none, and creates one in name order', async () => {
		client.listLibraries.mockResolvedValue([]);
		client.createLibrary.mockResolvedValue({ library_id: 'lib_new', name: 'Arcade', rom_count: 0 });
		render(ShelvesManager);
		expect(await screen.findByText(/No shelves yet/)).toBeTruthy();
		const create = screen.getByRole('button', { name: 'Create' }) as HTMLButtonElement;
		expect(create.disabled).toBe(true);
		await fireEvent.input(screen.getByLabelText('New shelf'), { target: { value: '  Arcade ' } });
		await fireEvent.click(create);
		await waitFor(() => expect(client.createLibrary).toHaveBeenCalledWith('Arcade'));
		expect(await screen.findByRole('link', { name: 'Arcade' })).toBeTruthy();
		expect((screen.getByLabelText('New shelf') as HTMLInputElement).value).toBe('');
	});

	it('renames a shelf and keeps the list in name order', async () => {
		client.listLibraries.mockResolvedValue([favourites, rpgs]);
		client.renameLibrary.mockResolvedValue({ ...favourites, name: 'Zelda-likes' });
		render(ShelvesManager);
		await fireEvent.click(await screen.findByRole('button', { name: 'Rename Favourites' }));
		const input = screen.getByLabelText('Name') as HTMLInputElement;
		expect(input.value).toBe('Favourites');
		await fireEvent.input(input, { target: { value: 'Zelda-likes' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(names()).toEqual(['RPGs', 'Zelda-likes']));
		expect(client.renameLibrary).toHaveBeenCalledWith('lib_fav', 'Zelda-likes');
	});

	it('asks before deleting, and keeps the shelf when deleting fails', async () => {
		client.listLibraries.mockResolvedValue([favourites, rpgs]);
		client.deleteLibrary.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(undefined);
		render(ShelvesManager);
		const ask = async () => {
			await fireEvent.click(await screen.findByRole('button', { name: 'Delete RPGs' }));
			return screen.getByRole('alertdialog', { name: 'Delete RPGs? Its ROMs stay in your library.' });
		};
		await fireEvent.click(within(await ask()).getByRole('button', { name: 'Delete' }));
		expect(await screen.findByRole('alert')).toBeTruthy();
		expect(names()).toEqual(['Favourites', 'RPGs']);
		await fireEvent.click(within(await ask()).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(names()).toEqual(['Favourites']));
		expect(client.deleteLibrary).toHaveBeenCalledWith('lib_rpg');
		expect(screen.queryByRole('alert')).toBeNull();
	});
});
