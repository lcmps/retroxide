import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import SelectionBar from './SelectionBar.svelte';

function handlers() {
	return { onselectall: vi.fn(), onclear: vi.fn(), ondone: vi.fn(), onaction: vi.fn() };
}

describe('SelectionBar', () => {
	it('waits for a pick before offering actions', () => {
		render(SelectionBar, { props: { count: 0, total: 12, allMatching: false, ...handlers() } });
		expect(screen.getByText('0 selected')).toBeTruthy();
		for (const name of ['Download zip', 'Fetch metadata', 'Use DAT names', 'Compress', 'Delete']) {
			expect((screen.getByRole('button', { name }) as HTMLButtonElement).disabled).toBe(true);
		}
		expect(screen.queryByRole('button', { name: 'Clear' })).toBeNull();
	});

	it('offers every action, and selecting all that match', async () => {
		const props = handlers();
		render(SelectionBar, { props: { count: 2, total: 240, allMatching: false, ...props } });
		expect(screen.getByRole('toolbar', { name: 'Selected ROMs' })).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Select all 240 matching' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Clear' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Done' }));
		expect(props.onaction).toHaveBeenCalledWith('delete');
		expect(props.onselectall).toHaveBeenCalledOnce();
		expect(props.onclear).toHaveBeenCalledOnce();
		expect(props.ondone).toHaveBeenCalledOnce();
	});

	it('stops offering to select all once everything is', () => {
		render(SelectionBar, { props: { count: 240, total: 240, allMatching: true, ...handlers() } });
		expect(screen.getByText('240 selected')).toBeTruthy();
		expect(screen.queryByRole('button', { name: /Select all/ })).toBeNull();
	});
});
