<script lang="ts">
	import Checkbox from '#lib/components/ui/Checkbox.svelte';
	import type { Webhook } from '#lib/api/types.js';
	import { formatName } from '#lib/notifications/webhooks.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		webhooks: Webhook[];
		selectedId: string | null;
		onselect: (id: string) => void;
		ontoggle: (webhook: Webhook, enabled: boolean) => void;
	};

	let { webhooks, selectedId, onselect, ontoggle }: Props = $props();

	const t = useTranslate(i18n);
	const timeFormat = $derived(new Intl.DateTimeFormat(i18n.locale, { dateStyle: 'short', timeStyle: 'short' }));

	function lastDelivery(webhook: Webhook): string {
		const last = webhook.last_delivery;
		if (!last) return t('notifications.list.never', 'Nothing sent yet');
		const when = timeFormat.format(new Date(last.at));
		switch (last.status) {
			case 'delivered':
				return t('notifications.list.delivered', 'Delivered {when}', { when });
			case 'failed':
				return t('notifications.list.failed', 'Failed {when}', { when });
			default:
				return t('notifications.list.pending', 'Sending since {when}', { when });
		}
	}
</script>

<ul class="webhooks">
	{#each webhooks as webhook (webhook.id)}
		<li class={['webhook', { 'webhook--selected': webhook.id === selectedId }]}>
			<button type="button" class="webhook__main" onclick={() => onselect(webhook.id)} aria-pressed={webhook.id === selectedId}>
				<span class="webhook__name">{webhook.name}</span>
				<span class="webhook__meta">
					{formatName(webhook.format, t)} · {webhook.host} · {t('notifications.list.events', '{count} events', { count: webhook.events.length })}
				</span>
				<span class={['webhook__status', { 'webhook__status--failed': webhook.last_delivery?.status === 'failed' }]}>{lastDelivery(webhook)}</span>
			</button>
			{#if !webhook.readable}
				<span class="badge" title={t('notifications.list.unreadableHint', 'The server secret changed, so its address must be entered again.')}>
					{t('notifications.list.unreadable', 'Needs re-entering')}
				</span>
			{/if}
			<label class="toggle">
				<Checkbox
					checked={webhook.enabled}
					onchange={(checked) => ontoggle(webhook, checked)}
					aria-label={t('notifications.list.enabledFor', 'Send to {name}', { name: webhook.name })}
				/>
				<span>{webhook.enabled ? t('notifications.list.on', 'On') : t('notifications.list.off', 'Off')}</span>
			</label>
		</li>
	{/each}
</ul>

<style>
	.webhooks {
		display: grid;
		gap: 0.5rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.webhook {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem 0.75rem;
		padding: 0.6rem 0.75rem;
		border: 2px solid var(--pixel-divider);
		border-radius: 0.35rem;
		background: var(--pixel-surface);
	}

	.webhook--selected {
		border-color: var(--pixel-accent-strong);
	}

	.webhook__main {
		display: grid;
		flex: 1 1 14rem;
		gap: 0.35rem;
		min-width: 0;
		padding: 0;
		border: 0;
		background: none;
		color: inherit;
		font: inherit;
		text-align: left;
		cursor: pointer;
	}

	.webhook__main:focus-visible {
		outline: 2px solid var(--pixel-focus);
		outline-offset: 4px;
	}

	.webhook__name {
		font-size: 0.6rem;
		overflow-wrap: anywhere;
	}

	.webhook__meta,
	.webhook__status {
		font-size: 0.45rem;
		line-height: 1.6;
		color: var(--pixel-muted);
		overflow-wrap: anywhere;
	}

	.webhook__status--failed {
		color: var(--pixel-danger-text);
	}

	.badge {
		padding: 0.25rem 0.45rem;
		border-radius: 0.3rem;
		background: var(--pixel-danger-text);
		color: var(--pixel-window, var(--pixel-panel));
		font-size: 0.45rem;
	}

	.toggle {
		display: inline-flex;
		align-items: center;
		gap: 0.35rem;
		font-size: 0.5rem;
		cursor: pointer;
	}
</style>
