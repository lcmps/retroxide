import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import type { JobItem } from '#lib/api/types.js';
import JobRow from './JobRow.svelte';

const now = Date.parse('2026-12-15T12:00:00Z');

function item(overrides: Partial<JobItem>): JobItem {
	return { id: 'q:1', kind: 'scrape', state: 'queued', attempt: 0, ...overrides };
}

describe('JobRow', () => {
	it('links the ROM and shows who, what and when', () => {
		render(JobRow, { props: { now, item: item({ rom_id: 'rom_1', rom_title: 'Chrono Trigger', platform: 'snes', uploader: 'alice@example.com', enqueued_at: '2026-12-15T11:55:00Z' }) } });
		expect(screen.getByRole('link', { name: 'Chrono Trigger' }).getAttribute('href')).toContain('/rom/rom_1');
		expect(screen.getByText('alice@example.com')).toBeTruthy();
		expect(screen.getByText('queued 5 minutes ago')).toBeTruthy();
	});

	it('offers retry and dismiss on a failure, with why it failed', async () => {
		const onretry = vi.fn();
		const ondismiss = vi.fn();
		const failed = item({ id: 'dl:4', state: 'failed', attempt: 3, reason: 'scraper down', filename: 'game.iso', failed_at: '2026-12-15T09:00:00Z' });
		render(JobRow, { props: { now, item: failed, onretry, ondismiss } });
		expect(screen.getByText('game.iso')).toBeTruthy();
		expect(screen.getByText('after 3 attempts')).toBeTruthy();
		expect(screen.getByText('scraper down')).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
		expect(onretry).toHaveBeenCalledWith(failed);
		expect(ondismiss).toHaveBeenCalledWith(failed);
	});

	it('says when what the work was about is gone', () => {
		render(JobRow, { props: { now, item: item({ id: 'dl:3', state: 'failed' }) } });
		expect(screen.getByText('No longer on the server')).toBeTruthy();
	});

	it('explains why identifying cannot be cancelled', () => {
		render(JobRow, { props: { now, item: item({ kind: 'identify' }) } });
		expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
		expect(screen.getByText("Identifying is part of the upload and can't be cancelled")).toBeTruthy();
	});

	it('shows a running compression with its progress and lets it be cancelled', async () => {
		const oncancel = vi.fn();
		render(JobRow, { props: { now, item: item({ id: 'cmp:rf_a', kind: 'compress', state: 'running', percent: 40 }), oncancel, note: 'Stopping...' } });
		expect((screen.getByRole('progressbar') as HTMLProgressElement).value).toBe(40);
		expect(screen.getByText('Stopping...')).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
		expect(oncancel).toHaveBeenCalledOnce();
	});

	it('disables its actions while one is under way', () => {
		render(JobRow, { props: { now, busy: true, item: item({}) } });
		expect((screen.getByRole('button', { name: 'Cancel' }) as HTMLButtonElement).disabled).toBe(true);
	});
});
