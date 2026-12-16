<script lang="ts">
	import { untrack } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { listWebhookDeliveries, retryWebhookDelivery } from '#lib/api/client.js';
	import type { WebhookDelivery } from '#lib/api/types.js';
	import { actionLabel } from '#lib/audit/labels.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		webhookId: string;
		/** Changes whenever the list should be read again, as after a test. */
		refreshKey?: number;
	};

	let { webhookId, refreshKey = 0 }: Props = $props();

	const t = useTranslate(i18n);
	const timeFormat = $derived(new Intl.DateTimeFormat(i18n.locale, { dateStyle: 'short', timeStyle: 'medium' }));

	let items = $state<WebhookDelivery[]>([]);
	let cursor = $state<string | null>(null);
	let loading = $state(false);
	let error = $state('');
	let retrying = $state<number | null>(null);

	$effect(() => {
		void refreshKey;
		const id = webhookId;
		untrack(() => void load(id));
	});

	async function load(id: string, after?: string): Promise<void> {
		loading = true;
		error = '';
		try {
			const page = await listWebhookDeliveries(id, after);
			if (id !== webhookId) return;
			items = after ? [...items, ...page.items] : page.items;
			cursor = page.next_cursor;
		} catch (caught) {
			error = getErrorMessage(caught, 'notifications.deliveries.errors.load', 'Failed to load the deliveries', t);
		} finally {
			loading = false;
		}
	}

	async function retry(delivery: WebhookDelivery): Promise<void> {
		retrying = delivery.id;
		error = '';
		try {
			await retryWebhookDelivery(delivery.id);
			await load(webhookId);
		} catch (caught) {
			error = getErrorMessage(caught, 'notifications.deliveries.errors.retry', 'Failed to retry the delivery', t);
		} finally {
			retrying = null;
		}
	}

	function eventName(action: string): string {
		return action === 'webhook.test' ? t('notifications.deliveries.test', 'Test') : actionLabel(action, t);
	}

	function statusText(delivery: WebhookDelivery): string {
		switch (delivery.status) {
			case 'delivered':
				return t('notifications.deliveries.status.delivered', 'Delivered');
			case 'failed':
				return t('notifications.deliveries.status.failed', 'Failed after {count} attempts', { count: delivery.attempt });
			default:
				return delivery.next_at && delivery.attempt > 0
					? t('notifications.deliveries.status.retrying', 'Retrying at {when} (attempt {count} failed)', {
							when: timeFormat.format(new Date(delivery.next_at)),
							count: delivery.attempt
						})
					: t('notifications.deliveries.status.pending', 'Waiting to be sent');
		}
	}
</script>

<section class="deliveries stack" aria-labelledby={`deliveries-${webhookId}`}>
	<h3 id={`deliveries-${webhookId}`}>{t('notifications.deliveries.title', 'Recent deliveries')}</h3>
	{#if error}
		<p class="message message--error" role="alert">{error}</p>
	{/if}
	{#if items.length === 0 && !loading && !error}
		<p class="message">{t('notifications.deliveries.empty', 'Nothing has been sent yet.')}</p>
	{:else}
		<ul>
			{#each items as delivery (delivery.id)}
				<li class={`delivery delivery--${delivery.status}`}>
					<div class="delivery__line">
						<span class="delivery__event">{eventName(delivery.event)}{delivery.subject ? ` · ${delivery.subject}` : ''}</span>
						<time datetime={delivery.created_at}>{timeFormat.format(new Date(delivery.created_at))}</time>
					</div>
					<div class="delivery__line">
						<span class="delivery__status">
							{statusText(delivery)}{delivery.last_status ? ` · HTTP ${delivery.last_status}` : ''}
						</span>
						{#if delivery.status === 'failed'}
							<ActionButton variant="secondary" class="delivery__retry" disabled={retrying !== null} onclick={() => retry(delivery)}>
								{retrying === delivery.id ? t('notifications.deliveries.retrying', 'Retrying...') : t('notifications.deliveries.retry', 'Retry')}
							</ActionButton>
						{/if}
					</div>
					{#if delivery.last_error && delivery.status !== 'delivered'}
						<p class="delivery__error">{delivery.last_error}</p>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
	{#if cursor}
		<ActionButton variant="secondary" disabled={loading} onclick={() => load(webhookId, cursor ?? undefined)}>
			{t('notifications.deliveries.more', 'Show older')}
		</ActionButton>
	{/if}
</section>

<style>
	.deliveries {
		--layout-gap: 0.6rem;
	}

	h3 {
		margin: 0;
		font-size: 0.6rem;
	}

	ul {
		display: grid;
		gap: 0.4rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.delivery {
		display: grid;
		gap: 0.3rem;
		padding: 0.5rem 0.65rem;
		border-left: 0.25rem solid var(--pixel-divider);
		background: var(--pixel-surface);
		font-size: 0.45rem;
		line-height: 1.6;
	}

	.delivery--failed {
		border-left-color: var(--pixel-danger-text);
	}

	.delivery--delivered {
		border-left-color: var(--pixel-accent-strong);
	}

	.delivery__line {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.3rem 0.75rem;
	}

	.delivery__event {
		font-size: 0.5rem;
		overflow-wrap: anywhere;
	}

	time,
	.delivery__status {
		color: var(--pixel-muted);
	}

	.delivery__error {
		margin: 0;
		color: var(--pixel-danger-text);
		font-family: ui-monospace, monospace;
		font-size: 0.55rem;
		overflow-wrap: anywhere;
	}

	:global(.delivery__retry) {
		min-width: 0;
		min-height: 1.6rem;
		padding: 0.35rem 0.7rem;
	}

	.message {
		margin: 0;
		font-size: 0.5rem;
		color: var(--pixel-muted);
	}

	.message--error {
		color: var(--pixel-danger-text);
	}
</style>
