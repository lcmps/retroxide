import type { TranslateFunction } from '#lib/i18n/helpers.js';
import type { Webhook, WebhookFormat, WebhookInput } from '#lib/api/types.js';

/** The events a webhook can subscribe to, in the order they are offered, and whether a new one is. */
export const NOTIFIABLE_EVENTS: readonly { action: string; byDefault: boolean; description: string }[] = [
	{ action: 'upload.identified', byDefault: true, description: 'An upload became a ROM in the library.' },
	{ action: 'upload.duplicate', byDefault: true, description: 'An upload was already in the library.' },
	{ action: 'job.failed', byDefault: true, description: 'Identifying a file or fetching its metadata failed for good.' },
	{ action: 'rom.scrape_no_match', byDefault: false, description: 'No metadata was found for a ROM.' },
	{ action: 'disc.compressed', byDefault: true, description: 'A disc was compressed to CHD, with the space saved.' },
	{ action: 'disc.compression_failed', byDefault: true, description: 'A disc could not be compressed.' },
	{ action: 'storage.low_space', byDefault: true, description: 'Space left for new files fell below the warning.' },
	{ action: 'storage.volume_offline', byDefault: true, description: 'A storage went offline, such as an unmounted network share.' },
	{ action: 'storage.volume_online', byDefault: true, description: 'A storage came back online.' },
	{ action: 'rom.bad_dump', byDefault: true, description: 'A ROM file was found to be a bad dump, or not to match its DAT.' },
	{ action: 'storage.drain_finished', byDefault: false, description: 'Every file was moved off a storage being emptied.' },
	{ action: 'auth.login_failed', byDefault: false, description: 'Someone failed to sign in.' }
];

export function defaultEvents(): string[] {
	return NOTIFIABLE_EVENTS.filter((event) => event.byDefault).map((event) => event.action);
}

export const FORMAT_NAMES: Record<WebhookFormat, string> = {
	generic: 'JSON (signed)',
	discord: 'Discord',
	ntfy: 'ntfy',
	gotify: 'Gotify'
};

/** Where to find each format's address. */
export const FORMAT_HINTS: Record<WebhookFormat, string> = {
	generic: 'Any address that accepts a JSON POST. Each request is signed so the receiver can check it came from here.',
	discord: 'In Discord: Server Settings → Integrations → Webhooks → Copy Webhook URL.',
	ntfy: 'The topic address, such as https://ntfy.sh/my-topic. Add an access token if the topic is protected.',
	gotify: 'The Gotify server address, such as https://gotify.example.com, and an application token.'
};

export function formatName(format: WebhookFormat, t: TranslateFunction): string {
	return t(`notifications.formats.${format}.name`, FORMAT_NAMES[format]);
}

export function formatHint(format: WebhookFormat, t: TranslateFunction): string {
	return t(`notifications.formats.${format}.hint`, FORMAT_HINTS[format]);
}

export function takesToken(format: WebhookFormat): boolean {
	return format === 'ntfy' || format === 'gotify';
}

/** What the form holds. URL and token are blank when editing: blank keeps what is stored. */
export type WebhookFormValues = {
	name: string;
	format: WebhookFormat;
	url: string;
	token: string;
	/** Editing only: remove the stored token. */
	removeToken: boolean;
	events: string[];
	enabled: boolean;
};

export function emptyForm(): WebhookFormValues {
	return { name: '', format: 'generic', url: '', token: '', removeToken: false, events: defaultEvents(), enabled: true };
}

export function formFor(webhook: Webhook): WebhookFormValues {
	return { name: webhook.name, format: webhook.format, url: '', token: '', removeToken: false, events: [...webhook.events], enabled: webhook.enabled };
}

export type WebhookFormErrors = Partial<Record<'name' | 'url' | 'token' | 'events', string>>;

/**
 * Checks the form. Editing (original set) needs no URL unless the stored one can no longer be
 * read, and a Gotify webhook needs a token unless one is stored and kept.
 */
export function validateWebhookForm(values: WebhookFormValues, original: Webhook | null, t: TranslateFunction): WebhookFormErrors {
	const errors: WebhookFormErrors = {};
	const name = values.name.trim();
	if (!name) {
		errors.name = t('notifications.form.errors.nameRequired', 'Give the webhook a name.');
	} else if ([...name].length > 100) {
		errors.name = t('notifications.form.errors.nameLong', 'Keep the name to 100 characters.');
	}
	const url = values.url.trim();
	const needsURL = original === null || !original.readable;
	if (!url && needsURL) {
		errors.url = t('notifications.form.errors.urlRequired', 'Enter the address to send to.');
	} else if (url && !isHttpURL(url)) {
		errors.url = t('notifications.form.errors.urlInvalid', 'Use an http:// or https:// address, without a user name or password.');
	} else if (url.length > 2048) {
		errors.url = t('notifications.form.errors.urlLong', 'The address is too long.');
	}
	if (values.format === 'gotify') {
		// A stored token is kept unless removed, or unreadable along with the rest of the secrets.
		const keepsStoredToken = original !== null && original.readable && original.has_token && !values.removeToken;
		if (!values.token.trim() && !keepsStoredToken) {
			errors.token = t('notifications.form.errors.tokenRequired', 'Gotify needs an application token.');
		}
	}
	if (values.events.length === 0) {
		errors.events = t('notifications.form.errors.eventsRequired', 'Choose at least one event.');
	}
	return errors;
}

function isHttpURL(value: string): boolean {
	try {
		const parsed = new URL(value);
		return (parsed.protocol === 'http:' || parsed.protocol === 'https:') && parsed.hostname !== '' && !parsed.username && !parsed.password;
	} catch {
		return false;
	}
}

/** The request for values: everything when creating, only what changed when editing. */
export function webhookInput(values: WebhookFormValues, original: Webhook | null): WebhookInput {
	const input: WebhookInput = {};
	const name = values.name.trim();
	const url = values.url.trim();
	const token = values.token.trim();
	if (original === null) {
		input.name = name;
		input.format = values.format;
		input.url = url;
		if (takesToken(values.format) && token) input.token = token;
		input.events = [...values.events];
		input.enabled = values.enabled;
		return input;
	}
	if (name !== original.name) input.name = name;
	if (values.format !== original.format) input.format = values.format;
	if (url) input.url = url;
	if (takesToken(values.format)) {
		if (token) input.token = token;
		else if (values.removeToken) input.token = '';
	}
	if (!sameEvents(values.events, original.events)) input.events = [...values.events];
	if (values.enabled !== original.enabled) input.enabled = values.enabled;
	return input;
}

function sameEvents(left: string[], right: string[]): boolean {
	return left.length === right.length && left.every((action) => right.includes(action));
}
