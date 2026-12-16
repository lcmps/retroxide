import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { WebhookDelivery } from '#lib/api/types.js';

const client = vi.hoisted(() => ({
	listWebhookDeliveries: vi.fn(),
	retryWebhookDelivery: vi.fn()
}));
vi.mock('#lib/api/client.js', () => client);

import DeliveryList from './DeliveryList.svelte';
import WebhookList from './WebhookList.svelte';

function delivery(overrides: Partial<WebhookDelivery>): WebhookDelivery {
	return {
		id: 1, event: 'job.failed', subject: 'Chrono Trigger', status: 'delivered', attempt: 1, last_status: 200,
		created_at: '2026-12-16T09:00:00Z', delivered_at: '2026-12-16T09:00:01Z', next_at: null, ...overrides
	};
}

describe('DeliveryList', () => {
	beforeEach(() => {
		vi.resetAllMocks();
	});

	it('lists deliveries and retries a failed one', async () => {
		client.listWebhookDeliveries.mockResolvedValueOnce({
			items: [
				delivery({ id: 3, status: 'failed', attempt: 8, last_status: 503, last_error: 'try later', delivered_at: null }),
				delivery({ id: 2, status: 'pending', attempt: 2, last_status: 500, next_at: '2026-12-16T09:10:00Z', delivered_at: null }),
				delivery({ id: 1, event: 'webhook.test', subject: undefined })
			],
			next_cursor: null
		});
		client.listWebhookDeliveries.mockResolvedValueOnce({ items: [delivery({ id: 3, status: 'pending', attempt: 0, delivered_at: null })], next_cursor: null });
		client.retryWebhookDelivery.mockResolvedValue(undefined);
		render(DeliveryList, { props: { webhookId: 'whk_1' } });
		expect(await screen.findByText(/Failed after 8 attempts · HTTP 503/)).toBeTruthy();
		expect(screen.getByText('try later')).toBeTruthy();
		expect(screen.getByText(/Retrying at .* \(attempt 2 failed\)/)).toBeTruthy();
		expect(screen.getByText('Test')).toBeTruthy();
		expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1);
		await fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
		await waitFor(() => expect(client.retryWebhookDelivery).toHaveBeenCalledWith(3));
		expect(await screen.findByText('Waiting to be sent · HTTP 200')).toBeTruthy();
	});

	it('says when nothing was sent', async () => {
		client.listWebhookDeliveries.mockResolvedValue({ items: [], next_cursor: null });
		render(DeliveryList, { props: { webhookId: 'whk_1' } });
		expect(await screen.findByText('Nothing has been sent yet.')).toBeTruthy();
		expect(client.listWebhookDeliveries).toHaveBeenCalledTimes(1);
	});
});

describe('WebhookList', () => {
	it('marks webhooks whose secrets need entering again, and toggles them', async () => {
		const ontoggle = vi.fn();
		render(WebhookList, {
			props: {
				webhooks: [
					{ id: 'whk_1', name: 'Phone', format: 'ntfy', host: 'ntfy.example.com', events: ['a', 'b'], enabled: true, has_token: false, readable: false,
						last_delivery: { status: 'failed', at: '2026-12-16T09:00:00Z' }, created_at: '', updated_at: '' }
				],
				selectedId: null,
				onselect: vi.fn(),
				ontoggle
			}
		});
		expect(screen.getByText('Needs re-entering')).toBeTruthy();
		expect(screen.getByText(/ntfy · ntfy.example.com · 2 events/)).toBeTruthy();
		expect(screen.getByText(/^Failed /)).toBeTruthy();
		await fireEvent.click(screen.getByRole('checkbox', { name: 'Send to Phone' }));
		expect(ontoggle).toHaveBeenCalledWith(expect.objectContaining({ id: 'whk_1' }), false);
	});
});
