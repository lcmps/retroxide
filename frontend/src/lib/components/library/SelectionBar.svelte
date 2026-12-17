<script lang="ts">
	import ActionButton from '#lib/components/ActionButton.svelte';
	import type { BulkAction } from '#lib/api/types.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	export type SelectionBarAction = BulkAction | 'download';

	type Props = {
		/** How many ROMs are selected. */
		count: number;
		/** How many ROMs match the search, when known. */
		total: number | null;
		/** Every ROM matching the search is selected. */
		allMatching: boolean;
		busy?: boolean;
		/** The selection is made in a library's view, so it can be taken out of that library. */
		inLibrary?: boolean;
		onselectall: () => void;
		onclear: () => void;
		ondone: () => void;
		onaction: (action: SelectionBarAction) => void;
	};

	let { count, total, allMatching, busy = false, inLibrary = false, onselectall, onclear, ondone, onaction }: Props = $props();

	const t = useTranslate(i18n);
	const countLabel = $derived(
		count === 1 ? t('library.bulk.selected.one', '1 selected') : t('library.bulk.selected.other', '{count} selected', { count })
	);
	const canSelectAll = $derived(!allMatching && total !== null && total > count);
	type Entry = { action: SelectionBarAction; label: () => string; variant: 'secondary' | 'danger' };
	const actions: Entry[] = $derived([
		{ action: 'download', label: () => t('library.bulk.actions.download', 'Download zip'), variant: 'secondary' },
		{ action: 'library_add', label: () => t('library.bulk.actions.libraryAdd', 'Add to library…'), variant: 'secondary' },
		...(inLibrary
			? [{ action: 'library_remove', label: () => t('library.bulk.actions.libraryRemove', 'Remove from this library'), variant: 'secondary' } satisfies Entry]
			: []),
		{ action: 'rescrape', label: () => t('library.bulk.actions.rescrape', 'Fetch metadata'), variant: 'secondary' },
		{ action: 'dat_name', label: () => t('library.bulk.actions.datName', 'Use DAT names'), variant: 'secondary' },
		{ action: 'compress', label: () => t('library.bulk.actions.compress', 'Compress'), variant: 'secondary' },
		{ action: 'delete', label: () => t('library.bulk.actions.delete', 'Delete'), variant: 'danger' }
	]);
</script>

<div class="selection-bar" role="toolbar" aria-label={t('library.bulk.toolbar', 'Selected ROMs')}>
	<p class="selection-bar__count" aria-live="polite">{countLabel}</p>
	<div class="selection-bar__picks">
		{#if canSelectAll}
			<button type="button" class="selection-bar__link" disabled={busy} onclick={onselectall}>
				{t('library.bulk.selectAll', 'Select all {total} matching', { total: total ?? 0 })}
			</button>
		{/if}
		{#if count > 0}
			<button type="button" class="selection-bar__link" disabled={busy} onclick={onclear}>{t('library.bulk.clear', 'Clear')}</button>
		{/if}
	</div>
	<div class="selection-bar__actions">
		{#each actions as { action, label, variant } (action)}
			<ActionButton type="button" {variant} aria-haspopup="dialog" disabled={busy || count === 0} onclick={() => onaction(action)}>
				{label()}
			</ActionButton>
		{/each}
		<ActionButton type="button" variant="secondary" disabled={busy} onclick={ondone}>{t('library.bulk.done', 'Done')}</ActionButton>
	</div>
</div>

<style>
	/* Stays at the bottom of the screen while the covers scroll beneath it. */
	.selection-bar {
		position: sticky;
		bottom: 0;
		z-index: 10;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.75rem 1.25rem;
		padding: 0.9rem 1.1rem;
		border-radius: 0.4rem;
		background: var(--pixel-window, var(--pixel-panel));
		color: var(--pixel-text);
		box-shadow: var(--pixel-window-frame, 0 0 0 2px var(--pixel-border, currentColor));
	}

	.selection-bar__count {
		margin: 0;
		font-size: 0.7rem;
	}

	.selection-bar__picks {
		display: flex;
		gap: 0.9rem;
	}

	.selection-bar__link {
		padding: 0;
		border: 0;
		background: none;
		color: inherit;
		font: inherit;
		font-size: 0.6rem;
		text-decoration: underline;
		cursor: pointer;
	}

	.selection-bar__link:disabled {
		cursor: default;
		opacity: 0.6;
	}

	.selection-bar__actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.6rem;
		margin-left: auto;
	}
</style>
