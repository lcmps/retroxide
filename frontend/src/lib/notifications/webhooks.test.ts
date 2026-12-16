import { describe, expect, it } from 'vitest';
import type { Webhook } from '#lib/api/types.js';
import { defaultEvents, emptyForm, formFor, NOTIFIABLE_EVENTS, validateWebhookForm, webhookInput } from './webhooks.js';

const t = (_key: string, fallback: string) => fallback;

const stored: Webhook = {
	id: 'whk_1',
	name: 'Phone',
	format: 'gotify',
	host: 'gotify.example.com',
	events: ['storage.low_space'],
	enabled: true,
	has_token: true,
	readable: true,
	last_delivery: null,
	created_at: '2026-12-16T09:00:00Z',
	updated_at: '2026-12-16T09:00:00Z'
};

describe('webhook form', () => {
	it('starts a new webhook with the default events ticked', () => {
		expect(emptyForm().events).toEqual(defaultEvents());
		expect(defaultEvents()).not.toContain('auth.login_failed');
		expect(defaultEvents()).not.toContain('rom.scrape_no_match');
		expect(NOTIFIABLE_EVENTS).toHaveLength(12);
		expect(defaultEvents()).toContain('rom.bad_dump');
		expect(defaultEvents()).not.toContain('storage.drain_finished');
	});

	it('needs a name, an address and an event for a new webhook', () => {
		const errors = validateWebhookForm({ ...emptyForm(), events: [] }, null, t);
		expect(Object.keys(errors).sort()).toEqual(['events', 'name', 'url']);
	});

	it('refuses addresses that are not http, or carry credentials', () => {
		for (const url of ['ftp://hooks.example.com', 'hooks.example.com', 'https://user:pass@hooks.example.com/']) {
			expect(validateWebhookForm({ ...emptyForm(), name: 'x', url }, null, t).url).toBeDefined();
		}
		expect(validateWebhookForm({ ...emptyForm(), name: 'x', url: 'http://192.168.1.5:8080/hook' }, null, t)).toEqual({});
	});

	it('keeps the stored address and token when editing', () => {
		expect(validateWebhookForm(formFor(stored), stored, t)).toEqual({});
		expect(validateWebhookForm({ ...formFor(stored), removeToken: true }, stored, t).token).toBeDefined();
		// Unreadable secrets must be entered again: the address, and Gotify's token.
		const unreadable = { ...stored, readable: false };
		expect(Object.keys(validateWebhookForm(formFor(unreadable), unreadable, t)).sort()).toEqual(['token', 'url']);
	});

	it('sends everything when creating, and only changes when editing', () => {
		const values = { ...emptyForm(), name: ' Hook ', url: 'https://h.example/in', token: 'ignored' };
		expect(webhookInput(values, null)).toEqual({ name: 'Hook', format: 'generic', url: 'https://h.example/in', events: defaultEvents(), enabled: true });
		expect(webhookInput(formFor(stored), stored)).toEqual({});
		expect(webhookInput({ ...formFor(stored), enabled: false, events: ['job.failed'] }, stored)).toEqual({ enabled: false, events: ['job.failed'] });
		expect(webhookInput({ ...formFor(stored), removeToken: true }, stored)).toEqual({ token: '' });
		expect(webhookInput({ ...formFor(stored), token: 'new', url: 'https://g.example' }, stored)).toEqual({ token: 'new', url: 'https://g.example' });
	});
});
