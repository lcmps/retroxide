import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const client = vi.hoisted(() => ({ getMissingGames: vi.fn(), downloadMissingCsv: vi.fn() }));
vi.mock('#lib/api/client.js', () => client);
const save = vi.hoisted(() => ({ saveFile: vi.fn() }));
vi.mock('#lib/helpers/save.js', () => save);

import MissingList from './MissingList.svelte';

const dat = { name: 'Sony - PlayStation', version: '1', source: 'libretro' as const, tracks: 'first' as const };

describe('MissingList', () => {
	beforeEach(() => vi.resetAllMocks());

	it('lists missing titles with their missing discs, and loads more', async () => {
		client.getMissingGames
			.mockResolvedValueOnce({
				platform: 'psx', dat, next_cursor: 'Beta (USA)',
				items: [
					{ title: 'Alpha (USA)', games: [{ name: 'Alpha (USA)', regions: ['USA'], flags: [] }] },
					{ title: 'Beta (USA)', discs: 2, missing_discs: [2], games: [{ name: 'Beta (USA) (Disc 2)', regions: ['USA'], flags: ['prototype'], disc: 2 }] }
				]
			})
			.mockResolvedValueOnce({ platform: 'psx', dat, next_cursor: null, items: [{ title: 'Gamma (Japan)', games: [{ name: 'Gamma (Japan)', regions: ['Japan'], flags: [] }] }] });
		render(MissingList, { platform: 'psx', platformName: 'PlayStation', filters: { region: 'USA' } });
		expect(await screen.findByText('Alpha (USA)')).toBeTruthy();
		expect(screen.getByText('Missing disc 2 of 2')).toBeTruthy();
		expect(screen.getByText('Prototype')).toBeTruthy();
		expect(client.getMissingGames).toHaveBeenCalledWith('psx', { region: 'USA', q: undefined, cursor: undefined, limit: 50 });
		await fireEvent.click(screen.getByRole('button', { name: 'Load more' }));
		expect(await screen.findByText('Gamma (Japan)')).toBeTruthy();
		expect(client.getMissingGames).toHaveBeenLastCalledWith('psx', { region: 'USA', q: undefined, cursor: 'Beta (USA)', limit: 50 });
		expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
	});

	it('searches, and says when nothing is missing', async () => {
		client.getMissingGames.mockResolvedValue({ platform: 'psx', dat, next_cursor: null, items: [] });
		render(MissingList, { platform: 'psx', platformName: 'PlayStation', filters: {} });
		expect(await screen.findByText('Nothing is missing: you have every title.')).toBeTruthy();
		await fireEvent.input(screen.getByLabelText('Search titles'), { target: { value: 'zel' } });
		await waitFor(() => expect(client.getMissingGames).toHaveBeenLastCalledWith('psx', { q: 'zel', cursor: undefined, limit: 50 }));
		expect(await screen.findByText('No missing title matches.')).toBeTruthy();
	});

	it('exports the whole list with the filters and search shown', async () => {
		client.getMissingGames.mockResolvedValue({
			platform: 'psx',
			dat,
			next_cursor: 'Alpha (USA)',
			items: [{ title: 'Alpha (USA)', games: [{ name: 'Alpha (USA)', regions: ['USA'], flags: [] }] }]
		});
		const blob = new Blob(['title\n']);
		client.downloadMissingCsv.mockResolvedValue({ blob, filename: 'retroxide-missing-psx-2026-12-17.csv' });
		render(MissingList, { platform: 'psx', platformName: 'PlayStation', filters: { region: 'USA' } });
		const button = (await screen.findByRole('button', { name: 'Export CSV' })) as HTMLButtonElement;
		await waitFor(() => expect(button.disabled).toBe(false));
		await fireEvent.click(button);
		await waitFor(() => expect(save.saveFile).toHaveBeenCalledWith(blob, 'retroxide-missing-psx-2026-12-17.csv'));
		expect(client.downloadMissingCsv).toHaveBeenCalledWith('psx', { region: 'USA', q: undefined });
	});

	it('says when the export fails', async () => {
		client.getMissingGames.mockResolvedValue({ platform: 'psx', dat, next_cursor: null, items: [{ title: 'Alpha (USA)', games: [] }] });
		client.downloadMissingCsv.mockRejectedValue(new Error('offline'));
		render(MissingList, { platform: 'psx', platformName: 'PlayStation', filters: {} });
		const button = (await screen.findByRole('button', { name: 'Export CSV' })) as HTMLButtonElement;
		await waitFor(() => expect(button.disabled).toBe(false));
		await fireEvent.click(button);
		expect(await screen.findByRole('alert')).toBeTruthy();
		expect(save.saveFile).not.toHaveBeenCalled();
	});
});
