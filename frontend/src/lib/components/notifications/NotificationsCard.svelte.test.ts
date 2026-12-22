import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Webhook } from '#lib/api/types.js';

const client = vi.hoisted(() => ({
	listWebhooks: vi.fn(),
	createWebhook: vi.fn(),
	updateWebhook: vi.fn(),
	deleteWebhook: vi.fn(),
	rotateWebhookSecret: vi.fn(),
	testWebhook: vi.fn(),
	listWebhookDeliveries: vi.fn(),
	retryWebhookDelivery: vi.fn()
}));
vi.mock('#lib/api/client.js', () => client);

import NotificationsCard from './NotificationsCard.svelte';

const created: Webhook = {
	id: 'whk_2', name: 'Server', format: 'generic', host: 'hooks.example.com', events: ['job.failed'], enabled: true,
	has_token: false, readable: true, last_delivery: null, created_at: '2026-12-16T09:00:00Z', updated_at: '2026-12-16T09:00:00Z'
};

describe('NotificationsCard', () => {
	beforeEach(() => {
		vi.resetAllMocks();
		client.listWebhookDeliveries.mockResolvedValue({ items: [], next_cursor: null });
	});

	// Saving a new webhook swaps the add form for the edit form; the secret must survive it.
	it('shows a new webhook its signing secret once, after the form changes over', async () => {
		client.listWebhooks.mockResolvedValue({ items: [], events: [{ action: 'job.failed', by_default: true }] });
		client.createWebhook.mockResolvedValue({ ...created, signing_secret: 'whsec_once' });
		render(NotificationsCard);
		await fireEvent.click(await screen.findByRole('button', { name: 'Add webhook' }));
		await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Server' } });
		await fireEvent.input(screen.getByLabelText('Address (URL)'), { target: { value: 'https://hooks.example.com/in' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add webhook' }));
		expect((await screen.findByTestId('signing-secret')).textContent).toBe('whsec_once');
		expect(screen.getByText(/you won't see it again/)).toBeTruthy();
		expect(screen.getByRole('heading', { name: 'Edit Server' })).toBeTruthy();
		expect(screen.getByText(/JSON \(signed\) · hooks.example.com/)).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'I have copied it' }));
		await waitFor(() => expect(screen.queryByTestId('signing-secret')).toBeNull());
	});
});
