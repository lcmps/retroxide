import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import { choose, shown } from '#lib/test/bits.js';
import Select from './Select.svelte';

const regions = [
	{ value: '', label: 'Any region' },
	{ value: 'Europe', label: 'Europe' },
	{ value: 'Japan', label: 'Japan' }
];

describe('Select', () => {
	it('treats an empty value as a choice of its own', async () => {
		const onchange = vi.fn();
		render(Select, { items: regions, value: '', onchange, 'aria-label': 'Region' });
		const trigger = screen.getByRole('combobox', { name: 'Region' });
		expect(shown(trigger)).toBe('Any region');
		await choose(trigger, 'Japan');
		expect(onchange).toHaveBeenLastCalledWith('Japan');
		expect(shown(trigger)).toBe('Japan');
		await choose(trigger, 'Any region');
		expect(onchange).toHaveBeenLastCalledWith('');
	});

	it('shows the placeholder while nothing has the value', () => {
		render(Select, { items: regions.slice(1), value: '', placeholder: 'Pick one', 'aria-label': 'Region' });
		expect(shown(screen.getByRole('combobox', { name: 'Region' }))).toBe('Pick one');
	});

	it('narrows a long list as it is typed in', async () => {
		const platforms = Array.from({ length: 20 }, (_, index) => ({ value: `p${index}`, label: `Platform ${index}` }));
		platforms.push({ value: 'gb', label: 'Game Boy' });
		const onchange = vi.fn();
		render(Select, { items: platforms, value: '', onchange, 'aria-label': 'Platform' });
		const input = screen.getByRole('combobox', { name: 'Platform' });
		expect(input.tagName).toBe('INPUT');
		await fireEvent.input(input, { target: { value: 'game' } });
		await fireEvent.keyDown(input, { key: 'ArrowDown' });
		expect((await screen.findAllByRole('option')).map((option) => option.getAttribute('data-value'))).toEqual(['gb']);
		await choose(input, 'Game Boy');
		expect(onchange).toHaveBeenLastCalledWith('gb');
	});

	it('says when nothing matches', async () => {
		render(Select, { items: regions, value: '', searchable: true, 'aria-label': 'Region' });
		const input = screen.getByRole('combobox', { name: 'Region' });
		await fireEvent.input(input, { target: { value: 'mars' } });
		await fireEvent.keyDown(input, { key: 'ArrowDown' });
		expect(await screen.findByText('Nothing matches')).toBeTruthy();
	});
});
