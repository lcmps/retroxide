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

<section class="page-shell stack" aria-labelledby="collection-title">
	<div class="heading">
		<h1 id="collection-title">{t('collection.title', 'Collection')}</h1>
		<p class="subtitle">
			{admin
				? t('collection.subtitleAdmin', "How much of each platform's known games the whole library holds, checked against the platform's DAT.")
				: t('collection.subtitle', "How much of each platform's known games your uploads hold, checked against the platform's DAT.")}
		</p>
	</div>

	<fieldset class="filters">
		<legend class="visually-hidden">{t('collection.filters', 'Filters')}</legend>
		<label class="field">
			<span>{t('collection.region', 'Region')}</span>
			<select bind:value={region}>
				<option value="">{t('collection.regionAny', 'Any region')}</option>
				{#each REGIONS as name (name)}
					<option value={name}>{name}</option>
				{/each}
			</select>
		</label>
		<div class="flags">
			<span>{t('collection.include', 'Also count')}</span>
			{#each HIDDEN_BY_DEFAULT as flag (flag)}
				<label class="flag">
					<input type="checkbox" checked={include.includes(flag)} onchange={(event) => toggle(flag, event.currentTarget.checked)} />
					{flagLabel(flag, t)}
				</label>
			{/each}
		</div>
	</fieldset>

	{#if loading && items.length === 0}
		<p class="state" role="status">{t('collection.loading', 'Loading...')}</p>
	{:else if error}
		<p class="state state--error" role="alert">{error}</p>
	{:else if items.length === 0}
		<p class="state" role="status">{t('collection.empty', 'No platform has a DAT yet. DATs are fetched for the platforms of your ROMs, so upload a ROM first.')}</p>
	{:else}
		<p class="total" aria-live="polite">
			{t('collection.total', '{owned} of {total} titles across {platforms} platforms', { owned, total, platforms: items.length })}
		</p>
		<CompletenessList {items} {selected} onselect={(platform) => (selected = selected === platform ? undefined : platform)} />
		{#if selectedItem}
			<MissingList platform={selectedItem.platform} platformName={selectedItem.platform_name} {filters} />
		{/if}
	{/if}

	{#if admin}
		<DatFiles onchanged={() => void load()} />
	{/if}
</section>

<style>
	h1 {
		margin: 0;
		font-size: 1.5rem;
		line-height: 1.35;
	}

	.heading {
		display: grid;
		gap: 0.5rem;
	}

	.subtitle,
	.total,
	.state {
		margin: 0;
		font-size: 0.55rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.state--error {
		color: var(--pixel-danger-text);
	}

	.filters {
		display: flex;
		flex-wrap: wrap;
		align-items: end;
		gap: 1rem 1.5rem;
		margin: 0;
		padding: 0;
		border: 0;
	}

	.field {
		display: grid;
		gap: 0.4rem;
		font-size: 0.55rem;
	}

	.field select {
		min-height: 2.4rem;
		padding: 0.4rem 0.6rem;
		border: 2px solid var(--pixel-border-strong);
		border-radius: 0.4rem;
		background: var(--pixel-panel);
		color: var(--pixel-text);
		font: inherit;
	}

	.flags {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem 0.9rem;
		font-size: 0.55rem;
	}

	.flag {
		display: inline-flex;
		align-items: center;
		gap: 0.35rem;
	}

	.visually-hidden {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
	}

	@media (max-width: 640px) {
		h1 {
			font-size: 1rem;
		}
	}
</style>
