import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Webhook } from '#lib/api/types.js';

const client = vi.hoisted(() => ({
	createWebhook: vi.fn(),
	updateWebhook: vi.fn(),
	deleteWebhook: vi.fn(),
	rotateWebhookSecret: vi.fn(),
	testWebhook: vi.fn()
}));
vi.mock('#lib/api/client.js', () => client);

import { ticked } from '#lib/test/bits.js';
import WebhookForm from './WebhookForm.svelte';

function webhook(overrides: Partial<Webhook> = {}): Webhook {
	return {
		id: 'whk_1', name: 'Phone', format: 'ntfy', host: 'ntfy.example.com', events: ['storage.low_space'], enabled: true,
		has_token: true, readable: true, last_delivery: null, created_at: '2026-12-16T09:00:00Z', updated_at: '2026-12-16T09:00:00Z',
		...overrides
	};
}

// The server lists the events and which are on by default.
const events = [
	{ action: 'disc.compressed', by_default: true },
	{ action: 'storage.low_space', by_default: true },
	{ action: 'auth.login_failed', by_default: false }
];

const handlers = () => ({ onsaved: vi.fn(), ondeleted: vi.fn(), oncancel: vi.fn(), ontested: vi.fn(), onsecret: vi.fn() });

describe('WebhookForm', () => {
	beforeEach(() => {
		vi.resetAllMocks();
	});

	it('starts with the default events ticked and checks the fields before saving', async () => {
		render(WebhookForm, { props: { webhook: null, events, ...handlers() } });
		expect(ticked(screen.getByRole('checkbox', { name: /Disc compressed/ }))).toBe(true);
		expect(ticked(screen.getByRole('checkbox', { name: /Failed sign-in/ }))).toBe(false);
		await fireEvent.click(screen.getByRole('button', { name: 'Add webhook' }));
		expect(screen.getByText('Give the webhook a name.')).toBeTruthy();
		expect(screen.getByText('Enter the address to send to.')).toBeTruthy();
		expect(client.createWebhook).not.toHaveBeenCalled();
	});

	it('hands a new generic webhook\'s signing secret up, and not to the list', async () => {
		const props = handlers();
		client.createWebhook.mockResolvedValue({ ...webhook({ format: 'generic', has_token: false }), signing_secret: 'whsec_abc' });
		render(WebhookForm, { props: { webhook: null, events, ...props } });
		await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Server' } });
		await fireEvent.input(screen.getByLabelText('Address (URL)'), { target: { value: 'https://hooks.example.com/in' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Add webhook' }));
		await waitFor(() => expect(props.onsecret).toHaveBeenCalledWith('whsec_abc'));
		expect(client.createWebhook).toHaveBeenCalledWith(expect.objectContaining({ name: 'Server', format: 'generic', url: 'https://hooks.example.com/in' }));
		// The parent is handed the webhook without its secret, so it is not kept in the list.
		expect(props.onsaved.mock.calls[0][0].signing_secret).toBeUndefined();
	});

	it('sends only what changed, keeping the stored address', async () => {
		client.updateWebhook.mockResolvedValue(webhook({ name: 'Pocket' }));
		render(WebhookForm, { props: { webhook: webhook(), events, ...handlers() } });
		expect((screen.getByLabelText('Address (URL)') as HTMLInputElement).placeholder).toBe('Leave blank to keep ntfy.example.com');
		await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Pocket' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(client.updateWebhook).toHaveBeenCalledWith('whk_1', { name: 'Pocket' }));
	});

	it('shows how a test went', async () => {
		const props = handlers();
		client.testWebhook.mockResolvedValue({ ok: false, status: 404, error: '404 Not Found' });
		render(WebhookForm, { props: { webhook: webhook(), events, ...props } });
		await fireEvent.click(screen.getByRole('button', { name: 'Send test' }));
		expect((await screen.findByTestId('test-result')).textContent).toContain('The test failed: 404 Not Found');
		expect(props.ontested).toHaveBeenCalled();
	});

	it('asks before deleting', async () => {
		const props = handlers();
		client.deleteWebhook.mockResolvedValue(undefined);
		render(WebhookForm, { props: { webhook: webhook(), events, ...props } });
		await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
		expect(client.deleteWebhook).not.toHaveBeenCalled();
		const ask = screen.getByRole('alertdialog', { name: 'Delete Phone and its history?' });
		await fireEvent.click(within(ask).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(props.ondeleted).toHaveBeenCalledWith('whk_1'));
	});

	it('asks for the address again when it can no longer be read', async () => {
		render(WebhookForm, { props: { webhook: webhook({ readable: false }), events, ...handlers() } });
		expect(screen.getByText(/can no longer be read/)).toBeTruthy();
		expect((screen.getByRole('button', { name: 'Send test' }) as HTMLButtonElement).disabled).toBe(true);
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		expect(screen.getByText('Enter the address to send to.')).toBeTruthy();
	});
});
