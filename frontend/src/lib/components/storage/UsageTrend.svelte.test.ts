import { fireEvent, render, screen } from '@testing-library/svelte';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import UsageTrend from './UsageTrend.svelte';
import { GIB } from './fixtures.js';

const point = (day: string, used: number) => ({
	day, volume_id: 'main', total_bytes: 100 * GIB, free_bytes: (100 - used) * GIB, rom_bytes: 0, image_bytes: 0, other_bytes: 0
});

describe('UsageTrend', () => {
	beforeAll(() => {
		// The chart reads its width as it changes; the test page never lays out.
		vi.stubGlobal(
			'ResizeObserver',
			class {
				observe(): void {}
				unobserve(): void {}
				disconnect(): void {}
			}
		);
	});

	it('draws used and total space, with a table for screen readers', () => {
		render(UsageTrend, { points: [point('2026-12-14', 10), point('2026-12-15', 20), point('2026-12-16', 30)] });
		expect(screen.getByRole('img', { name: 'Used space went from 10 GB to 30 GB.' })).toBeTruthy();
		const rows = screen.getAllByRole('row');
		expect(rows).toHaveLength(4);
		expect(rows[3].textContent).toContain('30 GB');
	});

	it('shows the day under the pointer', async () => {
		render(UsageTrend, { points: [point('2026-12-15', 20), point('2026-12-16', 30)] });
		await fireEvent.pointerMove(screen.getByRole('img'), { clientX: 0 });
		expect(screen.getByRole('status').textContent).toContain('20 GB');
	});
});
