<script lang="ts">
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { createWebhook, deleteWebhook, rotateWebhookSecret, testWebhook, updateWebhook } from '#lib/api/client.js';
	import type { Webhook, WebhookFormat, WebhookTestResult } from '#lib/api/types.js';
	import { WebhookFormatValues } from '#lib/api/generated.js';
	import { actionLabel } from '#lib/audit/labels.js';
	import { getValidationAwareErrorMessage } from '#lib/helpers/error.js';
	import {
		emptyForm,
		formatHint,
		formatName,
		formFor,
		NOTIFIABLE_EVENTS,
		takesToken,
		validateWebhookForm,
		webhookInput,
		type WebhookFormErrors,
		type WebhookFormValues
	} from '#lib/notifications/webhooks.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		/** The webhook being edited, or null to add one. */
		webhook: Webhook | null;
		onsaved: (webhook: Webhook) => void;
		ondeleted: (id: string) => void;
		oncancel: () => void;
		/** Told when a test was sent, so the delivery history can be read again. */
		ontested?: () => void;
		/**
		 * Handed a new signing secret, to show once. It goes to the parent, which outlives this
		 * form: saving a new webhook replaces the form with the one that edits it.
		 */
		onsecret: (secret: string) => void;
	};

	let { webhook, onsaved, ondeleted, oncancel, ontested, onsecret }: Props = $props();

	const t = useTranslate(i18n);
	const formId = $props.id();

	// The form is filled from the webhook it opens with; the parent remounts it for another.
	// svelte-ignore state_referenced_locally
	let values = $state<WebhookFormValues>(webhook ? formFor(webhook) : emptyForm());
	let errors = $state<WebhookFormErrors>({});
	let saving = $state(false);
	let error = $state('');
	let message = $state('');
	let confirmingDelete = $state(false);
	let testing = $state(false);
	let testResult = $state<WebhookTestResult | null>(null);

	const editing = $derived(webhook !== null);

	function toggleEvent(action: string, checked: boolean): void {
		values.events = checked ? [...values.events, action] : values.events.filter((event) => event !== action);
	}

	async function save(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (saving) return;
		errors = validateWebhookForm(values, webhook, t);
		if (Object.keys(errors).length > 0) return;
		saving = true;
		error = '';
		message = '';
		try {
			const input = webhookInput(values, webhook);
			const saved = webhook ? await updateWebhook(webhook.id, input) : await createWebhook(input);
			if (saved.signing_secret) onsecret(saved.signing_secret);
			values = { ...formFor(saved) };
			message = t('notifications.form.saved', 'Saved.');
			onsaved({ ...saved, signing_secret: undefined });
		} catch (caught) {
			error = getValidationAwareErrorMessage(caught, 'notifications.form.errors.save', 'Failed to save the webhook', t);
		} finally {
			saving = false;
		}
	}

	async function remove(): Promise<void> {
		if (!webhook) return;
		saving = true;
		error = '';
		try {
			await deleteWebhook(webhook.id);
			ondeleted(webhook.id);
		} catch (caught) {
			error = getValidationAwareErrorMessage(caught, 'notifications.form.errors.delete', 'Failed to delete the webhook', t);
			confirmingDelete = false;
		} finally {
			saving = false;
		}
	}

	async function sendTest(): Promise<void> {
		if (!webhook) return;
		testing = true;
		testResult = null;
		error = '';
		try {
			testResult = await testWebhook(webhook.id);
			ontested?.();
		} catch (caught) {
			error = getValidationAwareErrorMessage(caught, 'notifications.form.errors.test', 'Failed to send the test', t);
		} finally {
			testing = false;
		}
	}

	async function rotate(): Promise<void> {
		if (!webhook) return;
		saving = true;
		error = '';
		try {
			const rotated = await rotateWebhookSecret(webhook.id);
			if (rotated.signing_secret) onsecret(rotated.signing_secret);
		} catch (caught) {
			error = getValidationAwareErrorMessage(caught, 'notifications.form.errors.rotate', 'Failed to rotate the secret', t);
		} finally {
			saving = false;
		}
	}
</script>

<form class="webhook-form stack" onsubmit={save} novalidate aria-labelledby={`${formId}-title`}>
	<h3 id={`${formId}-title`}>
		{editing ? t('notifications.form.editTitle', 'Edit {name}', { name: webhook?.name ?? '' }) : t('notifications.form.addTitle', 'Add a webhook')}
	</h3>

	{#if webhook && !webhook.readable}
		<p class="notice" role="status">
			{t('notifications.form.unreadable', "This webhook's address and token can no longer be read, as the server secret changed. Enter them again to keep it working.")}
		</p>
	{/if}

	<div class="field">
		<label for={`${formId}-name`}>{t('notifications.form.name', 'Name')}</label>
		<input id={`${formId}-name`} bind:value={values.name} maxlength="100" aria-invalid={errors.name ? 'true' : undefined} autocomplete="off" />
		{#if errors.name}<p class="field__error">{errors.name}</p>{/if}
	</div>

	<div class="field">
		<label for={`${formId}-format`}>{t('notifications.form.format', 'Format')}</label>
		<select id={`${formId}-format`} bind:value={values.format} aria-describedby={`${formId}-format-hint`}>
			{#each WebhookFormatValues as format (format)}
				<option value={format}>{formatName(format as WebhookFormat, t)}</option>
			{/each}
		</select>
		<p class="field__hint" id={`${formId}-format-hint`}>{formatHint(values.format, t)}</p>
	</div>

	<div class="field">
		<label for={`${formId}-url`}>{t('notifications.form.url', 'Address (URL)')}</label>
		<input
			id={`${formId}-url`}
			type="url"
			bind:value={values.url}
			placeholder={editing && webhook?.readable ? t('notifications.form.keep', 'Leave blank to keep {host}', { host: webhook?.host ?? '' }) : 'https://'}
			spellcheck="false"
			autocomplete="off"
			aria-invalid={errors.url ? 'true' : undefined}
		/>
		{#if errors.url}<p class="field__error">{errors.url}</p>{/if}
	</div>

	{#if takesToken(values.format)}
		<div class="field">
			<label for={`${formId}-token`}>
				{values.format === 'gotify' ? t('notifications.form.appToken', 'Application token') : t('notifications.form.token', 'Access token (optional)')}
			</label>
			<input
				id={`${formId}-token`}
				type="password"
				bind:value={values.token}
				placeholder={editing && webhook?.has_token && webhook.readable ? t('notifications.form.keepToken', 'Leave blank to keep the stored token') : ''}
				autocomplete="new-password"
				spellcheck="false"
				aria-invalid={errors.token ? 'true' : undefined}
			/>
			{#if editing && webhook?.has_token && webhook.readable && values.format === 'ntfy'}
				<label class="check">
					<input type="checkbox" bind:checked={values.removeToken} />
					{t('notifications.form.removeToken', 'Remove the stored token')}
				</label>
			{/if}
			{#if errors.token}<p class="field__error">{errors.token}</p>{/if}
		</div>
	{/if}

	<fieldset class="events stack">
		<legend>{t('notifications.form.events', 'Send these events')}</legend>
		{#each NOTIFIABLE_EVENTS as event (event.action)}
			<label class="check check--event">
				<input type="checkbox" checked={values.events.includes(event.action)} onchange={(change) => toggleEvent(event.action, change.currentTarget.checked)} />
				<span>
					<span class="check__label">{actionLabel(event.action, t)}</span>
					<span class="check__description">{t(`notifications.events.${event.action}`, event.description)}</span>
				</span>
			</label>
		{/each}
		{#if errors.events}<p class="field__error">{errors.events}</p>{/if}
	</fieldset>

	<label class="check">
		<input type="checkbox" bind:checked={values.enabled} />
		{t('notifications.form.enabled', 'Send notifications to this webhook')}
	</label>

	{#if error}<p class="message message--error" role="alert">{error}</p>{/if}
	{#if message}<p class="message" role="status">{message}</p>{/if}
	{#if testResult}
		<p class={['message', { 'message--error': !testResult.ok }]} role="status" data-testid="test-result">
			{testResult.ok
				? t('notifications.form.testOk', 'The test was delivered (HTTP {status}).', { status: testResult.status ?? '' })
				: t('notifications.form.testFailed', 'The test failed: {error}', { error: testResult.error ?? '' })}
		</p>
	{/if}

	<div class="actions">
		<ActionButton type="submit" disabled={saving}>
			{saving ? t('common.status.saving', 'Saving...') : editing ? t('notifications.form.save', 'Save') : t('notifications.form.add', 'Add webhook')}
		</ActionButton>
		{#if webhook}
			<ActionButton variant="secondary" disabled={testing || !webhook.readable} onclick={sendTest}>
				{testing ? t('notifications.form.testing', 'Sending...') : t('notifications.form.test', 'Send test')}
			</ActionButton>
			{#if webhook.format === 'generic' && webhook.readable}
				<ActionButton variant="secondary" disabled={saving} onclick={rotate}>{t('notifications.form.rotate', 'New signing secret')}</ActionButton>
			{/if}
		{/if}
		<ActionButton variant="secondary" onclick={oncancel}>{t('notifications.form.close', 'Close')}</ActionButton>
		{#if webhook}
			{#if confirmingDelete}
				<span class="confirm" role="group" aria-label={t('notifications.form.confirmDelete', 'Delete {name} and its history?', { name: webhook.name })}>
					<span>{t('notifications.form.confirmDelete', 'Delete {name} and its history?', { name: webhook.name })}</span>
					<ActionButton variant="danger" disabled={saving} onclick={remove}>{t('notifications.form.confirmYes', 'Delete')}</ActionButton>
					<ActionButton variant="secondary" onclick={() => (confirmingDelete = false)}>{t('notifications.form.confirmNo', 'Keep')}</ActionButton>
				</span>
			{:else}
				<ActionButton variant="danger" onclick={() => (confirmingDelete = true)}>{t('notifications.form.delete', 'Delete')}</ActionButton>
			{/if}
		{/if}
	</div>
</form>

<style>
	.webhook-form {
		--layout-gap: 1rem;
	}

	h3 {
		margin: 0;
		font-size: 0.65rem;
	}

	.field {
		display: grid;
		gap: 0.4rem;
	}

	label {
		font-size: 0.55rem;
	}

	input:not([type='checkbox']),
	select {
		width: 100%;
		min-width: 0;
		min-height: 2.4rem;
		padding: 0.6rem 0.75rem;
		border: 0;
		border-radius: 0.5rem;
		background: var(--pixel-field);
		color: var(--pixel-text);
		font-size: 0.7rem;
	}

	input:not([type='checkbox']) {
		font-family: ui-monospace, monospace;
	}

	select {
		font-family: inherit;
		font-size: 0.6rem;
	}

	input:focus-visible,
	select:focus-visible {
		outline: 2px solid var(--pixel-focus);
		outline-offset: 2px;
	}

	.field__hint,
	.check__description {
		margin: 0;
		font-size: 0.45rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.field__error {
		margin: 0;
		font-size: 0.5rem;
		color: var(--pixel-danger-text);
	}

	.events {
		--layout-gap: 0.6rem;
		margin: 0;
		padding: 0.9rem 0 0;
		border: 0;
		border-top: 2px solid var(--pixel-divider);
	}

	legend {
		padding: 0 0 0.6rem;
		font-size: 0.6rem;
	}

	.check {
		display: flex;
		align-items: flex-start;
		gap: 0.5rem;
		cursor: pointer;
	}

	.check input {
		margin-top: 0.1rem;
	}

	.check--event > span {
		display: grid;
		gap: 0.2rem;
	}

	.notice {
		margin: 0;
		padding: 0.65rem 0.8rem;
		border-left: 0.3rem solid var(--pixel-danger-text);
		background: var(--pixel-surface);
		font-size: 0.5rem;
		line-height: 1.6;
	}

	.message {
		margin: 0;
		font-size: 0.55rem;
		line-height: 1.6;
		color: var(--pixel-muted);
		overflow-wrap: anywhere;
	}

	.message--error {
		color: var(--pixel-danger-text);
	}

	.actions,
	.confirm {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.6rem;
	}

	.confirm > span {
		font-size: 0.5rem;
	}
</style>
