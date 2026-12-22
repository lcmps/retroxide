<script lang="ts">
	import { Collapsible } from 'bits-ui';
	import { resolve } from '$app/paths';
	import CompressionProgress from '#lib/components/rom/CompressionProgress.svelte';
	import type { JobItem } from '#lib/api/types.js';
	import { actionsFor, formatAge } from '#lib/jobs/jobs.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		item: JobItem;
		/** The time ages are measured from, in milliseconds. */
		now: number;
		/** An action on this item is under way. */
		busy?: boolean;
		/** A short note on what happened to the item, such as a cancel arriving too late. */
		note?: string;
		onretry?: (item: JobItem) => void;
		oncancel?: (item: JobItem) => void;
		ondismiss?: (item: JobItem) => void;
	};

	let { item, now, busy = false, note, onretry, oncancel, ondismiss }: Props = $props();

	const t = useTranslate(i18n);
	const actions = $derived(actionsFor(item, t));
	// Work whose upload or disc has since been deleted has nothing left to name it by.
	const title = $derived(item.rom_title || item.filename || t('jobs.subjectGone', 'No longer on the server'));
	const when = $derived(item.state === 'failed' ? item.failed_at : item.enqueued_at);
	const age = $derived(when ? formatAge(when, now, i18n.locale) : '');
</script>

<li class="job" aria-busy={busy} title={item.id}>
	<div class="job-main">
		<p class="job-title">
			{#if item.rom_id}
				<a href={resolve('/rom/[rom_id]', { rom_id: item.rom_id })}>{title}</a>
			{:else}
				{title}
			{/if}
		</p>
		<p class="job-meta">
			{#if item.platform}<span>{item.platform}</span>{/if}
			{#if item.uploader}<span>{item.uploader}</span>{/if}
			{#if age}
				<time datetime={when}>
					{item.state === 'failed' ? t('jobs.failedAgo', 'failed {age}', { age }) : t('jobs.queuedAgo', 'queued {age}', { age })}
				</time>
			{/if}
			{#if item.state === 'failed' && item.attempt > 0}
				<span>{t('jobs.attempts', 'after {count} attempts', { count: item.attempt })}</span>
			{/if}
		</p>
		{#if item.kind === 'compress' && item.state === 'running'}
			<CompressionProgress percent={item.percent ?? null} />
		{/if}
		{#if item.reason}
			<Collapsible.Root class="job-reason">
				<Collapsible.Trigger class="job-reason__toggle">{t('jobs.whyFailed', 'Why it failed')}</Collapsible.Trigger>
				<Collapsible.Content>
					<p class="job-reason__text">{item.reason}</p>
				</Collapsible.Content>
			</Collapsible.Root>
		{/if}
		{#if note}<p class="job-note" role="status">{note}</p>{/if}
	</div>
	<div class="job-actions">
		{#if actions.retry}
			<button type="button" class="small-button" disabled={busy} onclick={() => onretry?.(item)}>{t('jobs.actions.retry', 'Retry')}</button>
		{/if}
		{#if actions.dismiss}
			<button type="button" class="small-button" disabled={busy} onclick={() => ondismiss?.(item)}>{t('jobs.actions.dismiss', 'Dismiss')}</button>
		{/if}
		{#if actions.cancel}
			<button type="button" class="small-button small-button--danger" disabled={busy} onclick={() => oncancel?.(item)}>{t('jobs.actions.cancel', 'Cancel')}</button>
		{:else if actions.cannotCancel}
			<span class="job-fixed" title={actions.cannotCancel}>{actions.cannotCancel}</span>
		{/if}
	</div>
</li>

<style>
	.job {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		justify-content: space-between;
		gap: 0.75rem 1rem;
		padding: 0.85rem 1rem;
		border-bottom: 1px solid var(--pixel-border);
	}

	.job:last-child {
		border-bottom: 0;
	}

	.job-main {
		display: grid;
		flex: 1 1 22rem;
		gap: 0.45rem;
		min-width: 0;
	}

	.job-title {
		margin: 0;
		font-size: 0.65rem;
		line-height: 1.6;
		overflow-wrap: anywhere;
	}

	.job-title a {
		color: inherit;
	}

	.job-meta {
		display: flex;
		flex-wrap: wrap;
		gap: 0.25rem 0.9rem;
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.6;
		color: var(--pixel-muted);
	}

	.job :global(.job-reason) {
		font-size: 0.5rem;
		line-height: 1.7;
	}

	/* Reads as a line that unfolds, like the disclosure it replaces. */
	.job :global(.job-reason__toggle) {
		min-height: 0;
		padding: 0;
		border: 0;
		background: none;
		color: var(--pixel-danger-text);
		font-size: inherit;
		cursor: pointer;
	}

	.job :global(.job-reason__toggle)::before {
		content: '+ ';
	}

	.job :global(.job-reason__toggle[data-state='open'])::before {
		content: '- ';
	}

	.job-reason__text {
		margin: 0.4rem 0 0;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}

	.job-note {
		margin: 0;
		font-size: 0.5rem;
		color: var(--pixel-muted);
	}

	.job-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
	}

	.job-fixed {
		max-width: 16rem;
		font-size: 0.45rem;
		line-height: 1.6;
		color: var(--pixel-muted);
	}

	.small-button {
		min-height: 2rem;
		padding: 0.45rem 0.8rem;
		border: 2px solid var(--pixel-border-strong);
		border-radius: 0.4rem;
		background: transparent;
		color: var(--pixel-text);
		font: inherit;
		font-size: 0.5rem;
		text-transform: uppercase;
		cursor: pointer;
	}

	.small-button:hover:not(:disabled) {
		background: var(--pixel-panel-strong);
	}

	.small-button--danger {
		border-color: var(--pixel-danger);
	}

	.small-button--danger:hover:not(:disabled) {
		background: var(--pixel-danger);
	}

	.small-button:disabled {
		opacity: 0.6;
		cursor: not-allowed;
	}
</style>
