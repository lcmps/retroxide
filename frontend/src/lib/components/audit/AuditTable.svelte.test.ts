import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import type { AuditEvent } from '#lib/api/types.js';
import AuditTable from './AuditTable.svelte';

const events: AuditEvent[] = [
	{
		id: 3, at: '2026-12-15T09:00:00Z', actor_kind: 'user', actor_id: 'usr_a', actor_name: 'alice@example.com',
		action: 'rom.updated', target_type: 'rom', target_id: 'rom_1', target_name: 'Chrono Trigger', ip: '10.0.0.2',
		request_id: 'req-1', details: { fields: ['title', 'genre'] }
	},
	{
		id: 2, at: '2026-12-15T08:00:00Z', actor_kind: 'user', actor_id: 'usr_a', actor_name: 'alice@example.com',
		action: 'rom.deleted', target_type: 'rom', target_id: 'rom_2', target_name: 'Gone Game'
	},
	{
		id: 1, at: '2026-12-15T07:00:00Z', actor_kind: 'anonymous', action: 'auth.login_failed',
		details: { identifier: 'mallory' }
	}
];

describe('AuditTable', () => {
	it('shows who did what to which target', () => {
		render(AuditTable, { props: { events } });
		expect(screen.getByText('ROM edited')).toBeTruthy();
		expect(screen.getByText('Failed sign-in')).toBeTruthy();
		expect(screen.getByText('Not signed in')).toBeTruthy();
		expect(screen.getAllByText('alice@example.com')).toHaveLength(2);
		expect(screen.getByText('10.0.0.2')).toBeTruthy();
	});

	it('links ROMs that still exist and shows deleted ones by name', () => {
		render(AuditTable, { props: { events } });
		expect(screen.getByRole('link', { name: 'Chrono Trigger' }).getAttribute('href')).toContain('/rom/rom_1');
		expect(screen.queryByRole('link', { name: 'Gone Game' })).toBeNull();
		expect(screen.getByText('Gone Game')).toBeTruthy();
	});

	it('stops linking a ROM once the log shows it deleted, and shortens long IDs', () => {
		const later: AuditEvent[] = [
			{ id: 9, at: '2026-12-15T10:00:00Z', actor_kind: 'user', action: 'rom.deleted', target_type: 'rom', target_id: 'rom_1', target_name: 'Chrono Trigger' },
			{ id: 8, at: '2026-12-15T09:30:00Z', actor_kind: 'user', action: 'upload.accepted', target_type: 'rom_file', target_id: 'rf_' + 'a'.repeat(64) },
			...events
		];
		render(AuditTable, { props: { events: later } });
		expect(screen.queryByRole('link', { name: 'Chrono Trigger' })).toBeNull();
		expect(screen.getByText('rf_aaaaaaaaaaaaa…')).toBeTruthy();
	});

	it('expands an event to show its details', async () => {
		render(AuditTable, { props: { events } });
		const toggles = screen.getAllByRole('button', { name: 'Details' });
		expect(toggles).toHaveLength(2);
		expect(screen.queryByText('title, genre')).toBeNull();
		await fireEvent.click(toggles[0]);
		expect(toggles[0].getAttribute('aria-expanded')).toBe('true');
		expect(screen.getByText('title, genre')).toBeTruthy();
		expect(screen.getByText('req-1')).toBeTruthy();
	});
});
