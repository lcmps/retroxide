<script lang="ts">
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { getMissingGames } from '#lib/api/client.js';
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
	<h2 id="missing-title">{t('collection.missing.title', 'Missing on {platform}', { platform: platformName })}</h2>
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
</section>

<style>
	h2 {
		margin: 0;
		font-size: 0.8rem;
	}

	.missing__search {
		display: grid;
		gap: 0.4rem;
		max-width: 24rem;
		font-size: 0.55rem;
	}

	.missing__search input {
		padding: 0.5rem 0.6rem;
		border: 2px solid var(--pixel-border-strong);
		border-radius: 0.4rem;
		background: var(--pixel-field);
		color: var(--pixel-text);
		font: inherit;
	}

	.missing__list {
		display: grid;
		gap: 0.25rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.missing__list li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.4rem 0.75rem;
		padding: 0.5rem 0;
		border-bottom: 1px solid var(--pixel-divider-subtle, var(--pixel-border));
		font-size: 0.55rem;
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
		padding: 0.2rem 0.4rem;
		border-radius: 0.3rem;
		background: var(--pixel-field);
		color: var(--pixel-muted);
		font-size: 0.5rem;
	}

	.tag--flag {
		color: var(--pixel-text);
	}

	.missing__state {
		margin: 0;
		font-size: 0.55rem;
		color: var(--pixel-muted);
	}

	.missing__error {
		margin: 0;
		font-size: 0.55rem;
		color: var(--pixel-danger-text);
	}
</style>
