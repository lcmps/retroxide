<script lang="ts">
	import { onMount } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import {
		drainStorageVolume,
		getStorage,
		getStorageHistory,
		removeStorageVolume,
		undrainStorageVolume,
		updateStorageVolume
	} from '#lib/api/client.js';
	import type { StorageHistoryPoint, StorageSnapshot, StorageVolume } from '#lib/api/types.js';
	import { formatBytes } from '#lib/helpers/format.js';
	import { topics, watch } from '#lib/live/live.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import DuplicateDiscs from './DuplicateDiscs.svelte';
	import { storageError } from './errors.js';
	import PlatformUsage from './PlatformUsage.svelte';
	import UsageTrend from './UsageTrend.svelte';
	import VolumeForm from './VolumeForm.svelte';
	import VolumeList from './VolumeList.svelte';

	const t = useTranslate(i18n);
	const MAX_VOLUMES = 16;
	/** While a volume is being emptied and the server cannot say how it moves, its progress is read again this often. */
	const DRAIN_REFRESH_MS = 10_000;
	/** A drain moves many files a second: its progress is read again at most this often. */
	const DRAIN_GAP_MS = 1_000;

	let snapshot = $state<StorageSnapshot | null>(null);
	let history = $state<StorageHistoryPoint[]>([]);
	let loading = $state(true);
	let busy = $state(false);
	let error = $state('');
	/** The volume open in the form: its id, 'new' to add one, or null for none. */
	let open = $state<string | null>(null);

	const volumes = $derived(snapshot?.volumes ?? []);
	const editing = $derived(volumes.find((volume) => volume.id === open) ?? null);
	const anyDraining = $derived(volumes.some((volume) => volume.state === 'draining' && !volume.drain?.done));

	onMount(() => {
		void load();
	});

	// While a volume drains, its progress is read again as the server reports it moving.
	$effect(() => {
		if (!anyDraining) return;
		return watch(
			[topics.storage],
			() => {
				getStorage()
					.then((loaded) => (snapshot = loaded))
					.catch(() => {
						// The last progress stays shown; the next change tries again.
					});
			},
			{ fallbackMs: DRAIN_REFRESH_MS, gapMs: DRAIN_GAP_MS }
		);
	});

	async function load(): Promise<void> {
		try {
			const [loaded, points] = await Promise.all([getStorage(), getStorageHistory()]);
			snapshot = loaded;
			history = points;
		} catch (caught) {
			error = storageError(caught, 'storage.errors.load', 'Failed to load the storage', t);
		} finally {
			loading = false;
		}
	}

	async function change(send: () => Promise<StorageSnapshot>, key: string, fallback: string): Promise<void> {
		if (busy) return;
		busy = true;
		error = '';
		try {
			snapshot = await send();
		} catch (caught) {
			error = storageError(caught, key, fallback, t);
		} finally {
			busy = false;
		}
	}

	function saved(updated: StorageSnapshot): void {
		snapshot = updated;
		open = null;
	}

	const move = (volume: StorageVolume, position: number) =>
		change(() => updateStorageVolume(volume.id, { position }), 'storage.errors.move', 'Failed to change the order');
	const drain = (volume: StorageVolume) => change(() => drainStorageVolume(volume.id), 'storage.errors.drain', 'Failed to start emptying the storage');
	const undrain = (volume: StorageVolume) =>
		change(() => undrainStorageVolume(volume.id), 'storage.errors.undrain', 'Failed to stop emptying the storage');
	const remove = (volume: StorageVolume) => change(() => removeStorageVolume(volume.id), 'storage.errors.remove', 'Failed to remove the storage');
</script>

<section class="card stack" aria-labelledby="storage-card-title">
	<header class="card__header">
		<h2 id="storage-card-title">{t('storage.title', 'Storage')}</h2>
		<p class="card__subtitle">
			{t('storage.subtitle', 'How much space the library takes, how much is left, and where files are kept.')}
		</p>
	</header>

	{#if loading}
		<p class="message">{t('storage.loading', 'Loading...')}</p>
	{:else}
		{#if error}<p class="message message--error" role="alert">{error}</p>{/if}
		{#if snapshot}
			{#if snapshot.room_for_new_files !== null}
				<p class="headline">
					<span class="headline__value">{formatBytes(snapshot.room_for_new_files, i18n.locale)}</span>
					<span class="headline__label">{t('storage.room', 'left for new files')}</span>
				</p>
			{/if}

			<VolumeList {volumes} {busy} onedit={(volume) => (open = volume.id)} onmove={move} ondrain={drain} onundrain={undrain} onremove={remove} />

			{#if open === 'new'}
				<VolumeForm volume={null} onsaved={saved} oncancel={() => (open = null)} />
			{:else if editing}
				{#key editing.id}
					<VolumeForm volume={editing} onsaved={saved} oncancel={() => (open = null)} />
				{/key}
			{:else}
				<div>
					<ActionButton disabled={busy || volumes.length >= MAX_VOLUMES} onclick={() => (open = 'new')}>{t('storage.add', 'Add storage')}</ActionButton>
				</div>
			{/if}

			<DuplicateDiscs onmerged={() => void load()} />

			<div class="charts">
				<UsageTrend points={history} />
				<PlatformUsage platforms={snapshot.platforms} />
			</div>
		{/if}
	{/if}
</section>

<style>
	.card {
		--layout-gap: 1.25rem;
		--storage-rom: #338ced;
		--storage-image: #e76624;
		--storage-other: #00a888;
		min-width: 0;
		padding: 1.25rem;
		border: 2px solid var(--pixel-window-border, var(--pixel-border));
		border-radius: 0.35rem;
		background: var(--pixel-window, var(--pixel-panel));
		box-shadow: var(--pixel-window-frame, none);
	}

	:global(:root[data-theme='light']) .card {
		--storage-rom: #257de0;
		--storage-image: #f47230;
		--storage-other: #00b894;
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

	.headline {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0.6rem;
		margin: 0;
	}

	.headline__value {
		font-size: 1.1rem;
	}

	.headline__label {
		font-size: 0.55rem;
		color: var(--pixel-muted);
	}

	.charts {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 22rem), 1fr));
		gap: 1.5rem;
		padding-top: 1rem;
		border-top: 2px solid var(--pixel-divider);
	}
</style>
