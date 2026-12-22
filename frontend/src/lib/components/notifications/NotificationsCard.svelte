<script lang="ts">
	import { onMount } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { listWebhooks, updateWebhook } from '#lib/api/client.js';
	import type { Webhook, WebhookEvent } from '#lib/api/types.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import DeliveryList from './DeliveryList.svelte';
	import SigningSecretPanel from './SigningSecretPanel.svelte';
	import WebhookForm from './WebhookForm.svelte';
	import WebhookList from './WebhookList.svelte';

	const t = useTranslate(i18n);
	const MAX_WEBHOOKS = 20;

	let webhooks = $state<Webhook[]>([]);
	/** The events a webhook can be sent, as the server lists them. */
	let events = $state<WebhookEvent[]>([]);
	let loading = $state(true);
	let error = $state('');
	/** The webhook open in the form: its id, 'new' to add one, or null for none. */
	let open = $state<string | null>(null);
	let deliveriesKey = $state(0);
	/** A signing secret just made, shown once until dismissed. */
	let secret = $state('');

	const selected = $derived(webhooks.find((webhook) => webhook.id === open) ?? null);

	onMount(() => {
		void load();
	});

	async function load(): Promise<void> {
		try {
			({ items: webhooks, events } = await listWebhooks());
		} catch (caught) {
			error = getErrorMessage(caught, 'notifications.errors.load', 'Failed to load the webhooks', t);
		} finally {
			loading = false;
		}
	}

	function saved(webhook: Webhook): void {
		const index = webhooks.findIndex((item) => item.id === webhook.id);
		if (index === -1) {
			webhooks = [...webhooks, webhook];
		} else {
			webhooks[index] = { ...webhook, last_delivery: webhooks[index].last_delivery };
		}
		open = webhook.id;
	}

	function deleted(id: string): void {
		webhooks = webhooks.filter((webhook) => webhook.id !== id);
		open = null;
		secret = '';
	}

	async function toggle(webhook: Webhook, enabled: boolean): Promise<void> {
		error = '';
		try {
			const updated = await updateWebhook(webhook.id, { enabled });
			const index = webhooks.findIndex((item) => item.id === webhook.id);
			if (index !== -1) webhooks[index] = { ...updated, last_delivery: webhook.last_delivery };
		} catch (caught) {
			error = getErrorMessage(caught, 'notifications.errors.toggle', 'Failed to change the webhook', t);
			webhooks = [...webhooks];
		}
	}

	async function tested(): Promise<void> {
		deliveriesKey += 1;
		try {
			webhooks = (await listWebhooks()).items;
		} catch {
			// The list shows the last delivery; leaving it as it was is harmless.
		}
	}
</script>

<section class="card stack" aria-labelledby="notifications-card-title">
	<header class="card__header">
		<h2 id="notifications-card-title">{t('notifications.title', 'Notifications')}</h2>
		<p class="card__subtitle">
			{t('notifications.subtitle', 'Send what the server does by itself, such as finished compressions and failed jobs, to a webhook, Discord, ntfy or Gotify.')}
		</p>
	</header>

	{#if loading}
		<p class="message">{t('notifications.loading', 'Loading...')}</p>
	{:else}
		{#if error}<p class="message message--error" role="alert">{error}</p>{/if}
		{#if webhooks.length === 0 && open !== 'new'}
			<p class="message">{t('notifications.empty', 'No webhooks yet.')}</p>
		{:else if webhooks.length > 0}
			<WebhookList {webhooks} selectedId={open} onselect={(id) => (open = open === id ? null : id)} ontoggle={toggle} />
		{/if}

		{#if secret}
			<SigningSecretPanel {secret} ondismiss={() => (secret = '')} />
		{/if}

		{#if open === 'new'}
			<WebhookForm webhook={null} {events} onsaved={saved} ondeleted={deleted} oncancel={() => (open = null)} onsecret={(made) => (secret = made)} />
		{:else if selected}
			{#key selected.id}
				<WebhookForm
					webhook={selected}
					{events}
					onsaved={saved}
					ondeleted={deleted}
					oncancel={() => (open = null)}
					ontested={tested}
					onsecret={(made) => (secret = made)}
				/>
				<DeliveryList webhookId={selected.id} refreshKey={deliveriesKey} />
			{/key}
		{:else}
			<div>
				<ActionButton disabled={webhooks.length >= MAX_WEBHOOKS} onclick={() => (open = 'new')}>{t('notifications.add', 'Add webhook')}</ActionButton>
			</div>
		{/if}
	{/if}
</section>

<style>
	.card {
		--layout-gap: 1.25rem;
		min-width: 0;
		padding: 1.25rem;
		border: 2px solid var(--pixel-window-border, var(--pixel-border));
		border-radius: 0.35rem;
		background: var(--pixel-window, var(--pixel-panel));
		box-shadow: var(--pixel-window-frame, none);
	}

	.card__header {
		display: grid;
		gap: 0.6rem;
	}

	h2 {
		margin: 0;
		font-size: 0.85rem;
	}

	.card__subtitle,
	.message {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.message--error {
		color: var(--pixel-danger-text);
	}
</style>
