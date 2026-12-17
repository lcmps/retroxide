<script lang="ts">
	import { onMount } from 'svelte';
	import CompletenessList from '#lib/components/dat/CompletenessList.svelte';
	import DatFiles from '#lib/components/dat/DatFiles.svelte';
	import MissingList from '#lib/components/dat/MissingList.svelte';
	import { getCompleteness, getProfile } from '#lib/api/client.js';
	import type { CompletenessFilters, DatFlag, PlatformCompleteness } from '#lib/api/types.js';
	import { flagLabel, HIDDEN_BY_DEFAULT } from '#lib/dat/labels.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	const t = useTranslate(i18n);
	/** The regions DATs most often name; a game can be in several. */
	const REGIONS = ['USA', 'Europe', 'Japan', 'World', 'Asia', 'Australia', 'Brazil', 'Canada', 'China', 'France', 'Germany', 'Italy', 'Korea', 'Spain'];

	let items = $state<PlatformCompleteness[]>([]);
	let loading = $state(true);
	let error = $state('');
	let admin = $state(false);
	let region = $state('');
	let include = $state<DatFlag[]>([]);
	let selected = $state<string | undefined>();
	/** Each load is numbered, so an answer to older filters is dropped. */
	let generation = 0;

	const filters = $derived<CompletenessFilters>({ region: region || undefined, include: include.length ? [...include] : undefined });
	const selectedItem = $derived(items.find((item) => item.platform === selected));
	const owned = $derived(items.reduce((sum, item) => sum + item.owned, 0));
	const total = $derived(items.reduce((sum, item) => sum + item.total, 0));

	async function load(): Promise<void> {
		const current = ++generation;
		loading = true;
		error = '';
		try {
			const loaded = await getCompleteness(filters);
			if (current !== generation) return;
			items = loaded;
		} catch (caught) {
			if (current !== generation) return;
			error = getErrorMessage(caught, 'collection.errors.load', 'Failed to load your collection', t);
		} finally {
			if (current === generation) loading = false;
		}
	}

	$effect(() => {
		void filters;
		void load();
	});

	function toggle(flag: DatFlag, on: boolean): void {
		include = on ? [...include, flag] : include.filter((item) => item !== flag);
	}

	onMount(() => {
		void i18n.initialize();
		void getProfile()
			.then((profile) => (admin = profile.role === 'admin'))
			.catch(() => {
				// The administrators' section stays hidden.
			});
	});
</script>

<svelte:head>
	<title>{t('collection.title', 'Collection')} · Retroxide</title>
</svelte:head>

<section class="page-shell" aria-labelledby="collection-title">
	<div class="collection-layout stack">
		<div class="collection-heading">
			<h1 id="collection-title">{t('collection.title', 'Collection')}</h1>
			{#if items.length > 0}
				<p class="collection-total" aria-live="polite">
					{t('collection.total', '{owned} of {total} titles across {platforms} platforms', { owned, total, platforms: items.length })}
				</p>
			{/if}
		</div>
		<p class="collection-intro">
			{admin
				? t('collection.subtitleAdmin', "How much of each platform's known games the whole library holds, checked against the platform's DAT.")
				: t('collection.subtitle', "How much of each platform's known games your uploads hold, checked against the platform's DAT.")}
		</p>

		<div class="collection-filters">
			<label class="collection-filter">
				<span>{t('collection.region', 'Region')}</span>
				<select bind:value={region}>
					<option value="">{t('collection.regionAny', 'Any region')}</option>
					{#each REGIONS as name (name)}
						<option value={name}>{name}</option>
					{/each}
				</select>
			</label>
			<fieldset class="collection-filter collection-flags">
				<legend>{t('collection.include', 'Also count')}</legend>
				<div class="collection-flags__options">
					{#each HIDDEN_BY_DEFAULT as flag (flag)}
						<label class="collection-flag">
							<input type="checkbox" checked={include.includes(flag)} onchange={(event) => toggle(flag, event.currentTarget.checked)} />
							{flagLabel(flag, t)}
						</label>
					{/each}
				</div>
			</fieldset>
		</div>

		{#if error}
			<p class="page-state page-state--error" role="alert">{error}</p>
		{:else if loading && items.length === 0}
			<p class="page-state" role="status">{t('collection.loading', 'Loading...')}</p>
		{:else if items.length === 0}
			<p class="page-state" role="status">{t('collection.empty', 'No platform has a DAT yet. DATs are fetched for the platforms of your ROMs, so upload a ROM first.')}</p>
		{:else}
			<CompletenessList {items} {selected} onselect={(platform) => (selected = selected === platform ? undefined : platform)} />
			{#if selectedItem}
				<MissingList platform={selectedItem.platform} platformName={selectedItem.platform_name} {filters} />
			{/if}
		{/if}

		{#if admin}
			<DatFiles onchanged={() => void load()} />
		{/if}
	</div>
</section>

<style>
	h1 {
		margin: 0;
		font-size: 1.5rem;
	}

	/* Centred as a block like the other pages; text inside stays left-aligned. */
	.collection-layout {
		width: 100%;
		max-width: 80rem;
		margin-inline: auto;
	}

	.collection-heading {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		justify-content: space-between;
		gap: 1rem;
	}

	.collection-intro,
	.collection-total {
		margin: 0;
		font-size: 0.55rem;
		line-height: 1.8;
		color: var(--pixel-muted);
	}

	.collection-filters {
		display: flex;
		flex-wrap: wrap;
		align-items: end;
		gap: 0.75rem 1rem;
	}

	.collection-filter {
		display: grid;
		gap: 0.4rem;
		min-width: min(100%, 11rem);
	}

	.collection-filter > span,
	.collection-flags legend {
		padding: 0;
		font-size: 0.5rem;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--pixel-muted);
	}

	.collection-filter select {
		font-size: 0.6rem;
	}

	.collection-flags {
		margin: 0;
		padding: 0;
		border: 0;
	}

	.collection-flags legend {
		margin-bottom: 0.4rem;
	}

	.collection-flags__options {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem 0.9rem;
		min-height: var(--pixel-control-height);
		font-size: 0.55rem;
	}

	.collection-flag {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
	}

	.page-state {
		margin: 0;
		font-size: 0.6rem;
		color: var(--pixel-muted);
	}

	.page-state--error {
		color: var(--pixel-danger-text);
	}

	@media (max-width: 640px) {
		h1 {
			font-size: 1rem;
		}
	}
</style>
