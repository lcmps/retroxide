<script lang="ts">
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { downloadMissingCsv, getMissingGames } from '#lib/api/client.js';
	import { saveFile } from '#lib/helpers/save.js';
	import type { CompletenessFilters, MissingTitle } from '#lib/api/types.js';
	import { flagLabel } from '#lib/dat/labels.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		platform: string;
		platformName: string;
		filters: CompletenessFilters;
	};

	let { platform, platformName, filters }: Props = $props();

	const t = useTranslate(i18n);
	const SEARCH_DEBOUNCE_MS = 250;
	const PAGE = 50;

	let search = $state('');
	let items = $state<MissingTitle[]>([]);
	let cursor = $state<string | null>(null);
	let loading = $state(false);
	let error = $state('');
	/** Each load is numbered, so an answer to an older search is dropped. */
	let generation = 0;

	async function load(reset: boolean): Promise<void> {
		const current = ++generation;
		loading = true;
		error = '';
		try {
			const page = await getMissingGames(platform, { ...filters, q: search.trim() || undefined, cursor: reset ? undefined : (cursor ?? undefined), limit: PAGE });
			if (current !== generation) return;
			items = reset ? page.items : [...items, ...page.items];
			cursor = page.next_cursor;
		} catch (caught) {
			if (current !== generation) return;
			error = getErrorMessage(caught, 'collection.missing.error', 'Failed to load the missing games', t);
		} finally {
			if (current === generation) loading = false;
		}
	}

	let exporting = $state(false);
	let exportError = $state('');

	/** Saves the whole list, as filtered and searched, not only the pages loaded. */
	async function exportCsv(): Promise<void> {
		exporting = true;
		exportError = '';
		try {
			const { blob, filename } = await downloadMissingCsv(platform, { ...filters, q: search.trim() || undefined });
			saveFile(blob, filename);
		} catch (caught) {
			exportError = getErrorMessage(caught, 'collection.missing.exportError', 'Failed to export the missing list', t);
		} finally {
			exporting = false;
		}
	}

	// A new platform, filter or search starts from the first page.
	$effect(() => {
		void platform;
		void filters;
		const delayed = search;
		const timer = setTimeout(() => void load(true), delayed ? SEARCH_DEBOUNCE_MS : 0);
		return () => clearTimeout(timer);
	});
</script>

<section class="missing stack" aria-labelledby="missing-title">
	<div class="missing__head">
		<h2 id="missing-title">{t('collection.missing.title', 'Missing on {platform}', { platform: platformName })}</h2>
		<ActionButton type="button" variant="secondary" disabled={exporting || items.length === 0} aria-busy={exporting} onclick={() => void exportCsv()}>
			{exporting ? t('collection.missing.exporting', 'Exporting...') : t('collection.missing.export', 'Export CSV')}
		</ActionButton>
	</div>
	<label class="missing__search">
		<span>{t('collection.missing.search', 'Search titles')}</span>
		<input type="search" bind:value={search} autocomplete="off" />
	</label>
	{#if items.length === 0 && loading}
		<p class="missing__state" role="status">{t('collection.missing.loading', 'Loading...')}</p>
	{:else if items.length === 0 && !error}
		<p class="missing__state" role="status">
			{search.trim() ? t('collection.missing.noMatch', 'No missing title matches.') : t('collection.missing.none', 'Nothing is missing: you have every title.')}
		</p>
	{:else}
		<ul class="missing__list" aria-busy={loading}>
			{#each items as title (title.title)}
				<li>
					<span class="missing__name">{title.title}</span>
					{#if title.discs && title.missing_discs?.length && title.missing_discs.length < title.discs}
						<span class="missing__discs">
							{t('collection.missing.discs', 'Missing disc {discs} of {count}', { discs: title.missing_discs.join(', '), count: title.discs })}
						</span>
					{/if}
					<span class="missing__tags">
						{#each [...new Set(title.games.flatMap((game) => game.regions))] as region (region)}
							<span class="tag">{region}</span>
						{/each}
						{#each [...new Set(title.games.flatMap((game) => game.flags))] as flag (flag)}
							<span class="tag tag--flag">{flagLabel(flag, t)}</span>
						{/each}
					</span>
				</li>
			{/each}
		</ul>
		{#if cursor}
			<ActionButton type="button" variant="secondary" disabled={loading} aria-busy={loading} onclick={() => void load(false)}>
				{loading ? t('collection.missing.loading', 'Loading...') : t('collection.missing.more', 'Load more')}
			</ActionButton>
		{/if}
	{/if}
	{#if error}<p class="missing__error" role="alert">{error}</p>{/if}
	{#if exportError}<p class="missing__error" role="alert">{exportError}</p>{/if}
</section>

<style>
	.missing {
		--layout-gap: 1.25rem;
		min-width: 0;
		padding: 1.25rem;
		border: 2px solid var(--pixel-window-border, var(--pixel-border));
		border-radius: 0.35rem;
		background: var(--pixel-window, var(--pixel-panel));
		box-shadow: var(--pixel-window-frame, none);
	}

	.missing__head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.75rem;
	}

	h2 {
		margin: 0;
		font-size: 0.85rem;
	}

	.missing__search {
		display: grid;
		gap: 0.4rem;
		max-width: 24rem;
	}

	.missing__search span {
		font-size: 0.5rem;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--pixel-muted);
	}

	.missing__search input {
		font-size: 0.6rem;
	}

	.missing__list {
		display: grid;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.missing__list li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.4rem 0.75rem;
		padding: 0.45rem 0.5rem;
		border-bottom: 1px solid var(--pixel-divider-subtle);
		font-size: 0.55rem;
		line-height: 1.6;
	}

	.missing__name {
		overflow-wrap: anywhere;
	}

	.missing__discs {
		color: var(--pixel-danger-text);
	}

	.missing__tags {
		display: inline-flex;
		flex-wrap: wrap;
		gap: 0.3rem;
	}

	.tag {
		padding: 0.15rem 0.4rem;
		border: 1px solid var(--pixel-border);
		font-size: 0.45rem;
		color: var(--pixel-muted);
	}

	.tag--flag {
		color: var(--pixel-text);
	}

	.missing__state,
	.missing__error {
		margin: 0;
		font-size: 0.6rem;
		color: var(--pixel-muted);
	}

	.missing__error {
		color: var(--pixel-danger-text);
	}
</style>
