import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import type { AuditFilters, ManagedUser } from '#lib/api/types.js';
import { choose, shown } from '#lib/test/bits.js';
import AuditFiltersBar from './AuditFilters.svelte';

const users = [{ id: 'usr_a', email: 'alice@example.com', username: 'alice' }] as ManagedUser[];

describe('AuditFilters', () => {
	it('reports each change with the other filters kept', async () => {
		const onchange = vi.fn<(filters: AuditFilters) => void>();
		render(AuditFiltersBar, { filters: { from: '2026-12-01' }, users, onchange });
		await choose(screen.getByLabelText('Action'), 'ROMs');
		expect(onchange).toHaveBeenLastCalledWith({ from: '2026-12-01', action: 'rom.' });
		await choose(screen.getByLabelText('Who'), 'alice');
		expect(onchange).toHaveBeenLastCalledWith({ from: '2026-12-01', actor: 'usr_a' });
	});

	it('offers to clear only when something is filtered', async () => {
		const onchange = vi.fn<(filters: AuditFilters) => void>();
		const { rerender } = render(AuditFiltersBar, { filters: {}, users, onchange });
		expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
		await rerender({ filters: { action: 'auth.' }, users, onchange });
		await fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
		expect(onchange).toHaveBeenLastCalledWith({});
	});

	it('keeps a deleted account selectable when the URL names it', () => {
		render(AuditFiltersBar, { filters: { actor: 'usr_gone' }, users, onchange: vi.fn() });
		expect(shown(screen.getByLabelText('Who'))).toBe('usr_gone');
	});
});
