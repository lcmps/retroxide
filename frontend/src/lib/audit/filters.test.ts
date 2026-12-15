import { describe, expect, it } from 'vitest';
import { applyFiltersToParams, filtersFromParams, hasFilters } from './filters';

describe('audit filters', () => {
	it('reads known groups, an actor, and well-formed days from the URL', () => {
		const params = new URLSearchParams('action=rom.&actor=usr_1&from=2026-12-01&to=2026-12-15');
		expect(filtersFromParams(params)).toEqual({ action: 'rom.', actor: 'usr_1', from: '2026-12-01', to: '2026-12-15' });
	});

	it('ignores unknown groups and malformed days', () => {
		expect(filtersFromParams(new URLSearchParams('action=drop.table&from=yesterday&to=2026-1-1'))).toEqual({});
	});

	it('writes filters into the URL, keeping other parameters and dropping empty ones', () => {
		const params = applyFiltersToParams(new URLSearchParams('keep=1&actor=old'), { action: 'auth.', actor: '' });
		expect(params.get('keep')).toBe('1');
		expect(params.get('action')).toBe('auth.');
		expect(params.has('actor')).toBe(false);
	});

	it('knows when anything is filtered', () => {
		expect(hasFilters({})).toBe(false);
		expect(hasFilters({ actor: '  ' })).toBe(false);
		expect(hasFilters({ from: '2026-12-01' })).toBe(true);
	});
});
