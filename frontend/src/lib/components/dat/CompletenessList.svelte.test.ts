import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import CompletenessList from './CompletenessList.svelte';

describe('CompletenessList', () => {
	it('shows each platform as owned of total, and picks one', async () => {
		const onselect = vi.fn();
		render(CompletenessList, {
			items: [{ platform: 'gb', platform_name: 'Game Boy', owned: 1, total: 3, dat: { name: 'Nintendo - Game Boy', version: '1', source: 'libretro', tracks: 'all' } }],
			selected: 'gb',
			onselect
		});
		expect(screen.getByText('1 of 3 (33.3%)')).toBeTruthy();
		expect(screen.getByRole('meter', { name: 'Game Boy: 1 of 3 titles' }).getAttribute('aria-valuenow')).toBe('1');
		const button = screen.getByRole('button', { name: /Game Boy/ });
		expect(button.getAttribute('aria-pressed')).toBe('true');
		await fireEvent.click(button);
		expect(onselect).toHaveBeenCalledWith('gb');
	});
});
