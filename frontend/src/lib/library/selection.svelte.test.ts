import { describe, expect, it } from 'vitest';
import { LibrarySelection, skippedByReason } from './selection.svelte';

const order = ['a', 'b', 'c', 'd', 'e'];

describe('LibrarySelection', () => {
	it('picks and unpicks one at a time', () => {
		const selection = new LibrarySelection();
		selection.toggle(order, 1);
		selection.toggle(order, 3);
		selection.toggle(order, 1);
		expect([...selection.ids]).toEqual(['d']);
		expect(selection.has('d')).toBe(true);
		expect(selection.count(100)).toBe(1);
		expect(selection.toSelection({ search: 'mario' })).toEqual({ rom_ids: ['d'] });
	});

	it('picks a range from the last pick', () => {
		const selection = new LibrarySelection();
		selection.toggle(order, 3);
		selection.toggle(order, 1, true);
		expect([...selection.ids].sort()).toEqual(['b', 'c', 'd']);
		// Without a pick to start from, a range picks just the one.
		const fresh = new LibrarySelection();
		fresh.toggle(order, 4, true);
		expect([...fresh.ids]).toEqual(['e']);
	});

	it('selects everything matching less what is unpicked', () => {
		const selection = new LibrarySelection();
		selection.toggle(order, 0);
		selection.selectAllMatching();
		expect(selection.has('a') && selection.has('e')).toBe(true);
		selection.toggle(order, 2);
		expect(selection.has('c')).toBe(false);
		expect(selection.count(240)).toBe(239);
		expect(selection.toSelection({ search: 'mario', platform: '' })).toEqual({ filter: { search: 'mario' }, exclude: ['c'] });
		// A range picks back what was unpicked.
		selection.toggle(order, 4, true);
		expect(selection.has('c')).toBe(true);
		expect(selection.toSelection({})).toEqual({ filter: {} });
		expect(selection.toSelection({ search: '', library: 'lib_fav' })).toEqual({ filter: { library: 'lib_fav' } });
	});

	it('forgets everything on leaving selection mode', () => {
		const selection = new LibrarySelection();
		selection.enter();
		selection.selectAllMatching();
		selection.exit();
		expect(selection.active).toBe(false);
		expect(selection.allMatching).toBe(false);
		expect(selection.count(10)).toBe(0);
	});
});

describe('skippedByReason', () => {
	it('counts skipped ROMs by reason, most common first', () => {
		const result = { done: 2, skipped: [{ id: 'a', code: 'failed' as const }, { id: 'b', code: 'not_found' as const }, { id: 'c', code: 'not_found' as const }] };
		expect(skippedByReason(result)).toEqual([['not_found', 2], ['failed', 1]]);
	});
});
