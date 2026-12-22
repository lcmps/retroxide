import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import ConfirmDialog from './ConfirmDialog.svelte';

describe('ConfirmDialog', () => {
	it('asks, then runs the action', async () => {
		const onconfirm = vi.fn();
		render(ConfirmDialog, { open: true, title: 'Delete Mario?', description: 'This cannot be undone.', confirmLabel: 'Delete', onconfirm });
		const dialog = await screen.findByRole('alertdialog', { name: 'Delete Mario?' });
		expect(within(dialog).getByText('This cannot be undone.')).toBeTruthy();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
		expect(onconfirm).toHaveBeenCalledOnce();
	});

	it('closes on cancel', async () => {
		render(ConfirmDialog, { open: true, title: 'Delete Mario?', confirmLabel: 'Delete', onconfirm: vi.fn() });
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }));
		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
	});

	it('stays open, and says what it is doing, while the action runs', async () => {
		render(ConfirmDialog, { open: true, title: 'Delete Mario?', confirmLabel: 'Delete', busyLabel: 'Deleting...', busy: true, onconfirm: vi.fn() });
		const dialog = await screen.findByRole('alertdialog');
		const cancel = within(dialog).getByRole('button', { name: 'Cancel' }) as HTMLButtonElement;
		expect(cancel.disabled).toBe(true);
		expect((within(dialog).getByRole('button', { name: 'Deleting...' }) as HTMLButtonElement).disabled).toBe(true);
		await fireEvent.keyDown(dialog, { key: 'Escape' });
		expect(screen.getByRole('alertdialog')).toBeTruthy();
	});
});
