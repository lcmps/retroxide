<script lang="ts">
	import type { StoragePlatformUsage } from '#lib/api/types.js';
	import { formatBytes } from '#lib/helpers/format.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { topPlatforms } from '#lib/storage/storage.js';

	let { platforms }: { platforms: StoragePlatformUsage[] } = $props();

	const t = useTranslate(i18n);
	const rows = $derived(topPlatforms(platforms, 10, t('storage.platforms.other', 'Other platforms')));
	const largest = $derived(Math.max(1, ...rows.map((row) => row.bytes)));
</script>

<section class="platforms stack" aria-labelledby="storage-platforms-title">
	<h3 id="storage-platforms-title">{t('storage.platforms.title', 'ROMs by platform')}</h3>
	{#if rows.length === 0}
		<p class="message">{t('storage.platforms.empty', 'No ROMs yet.')}</p>
	{:else}
		<ol class="rows">
			{#each rows as row (row.platform || 'other')}
				<li class="row" title={t('storage.platforms.files', '{count} files', { count: row.files })}>
					<span class="row__name">{row.name}</span>
					<span class="row__track" aria-hidden="true"><span class="row__bar" style:width={`${(row.bytes / largest) * 100}%`}></span></span>
					<span class="row__value">{formatBytes(row.bytes, i18n.locale)}</span>
				</li>
			{/each}
		</ol>
	{/if}
</section>

<style>
	.platforms {
		--layout-gap: 0.75rem;
	}

	h3 {
		margin: 0;
		font-size: 0.65rem;
	}

	.message {
		margin: 0;
		font-size: 0.5rem;
		color: var(--pixel-muted);
	}

	.rows {
		display: grid;
		gap: 0.45rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.row {
		display: grid;
		grid-template-columns: minmax(6rem, 12rem) minmax(0, 1fr) 4.5rem;
		align-items: center;
		gap: 0.6rem;
		font-size: 0.5rem;
	}

	.row__name {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.row__track {
		height: 0.6rem;
	}

	.row__bar {
		display: block;
		height: 100%;
		min-width: 2px;
		border-radius: 0 4px 4px 0;
		background: var(--storage-rom, #338ced);
	}

	.row__value {
		text-align: right;
		color: var(--pixel-muted);
	}

	@media (max-width: 40rem) {
		.row {
			grid-template-columns: minmax(0, 1fr) 4.5rem;
		}

		.row__track {
			grid-column: 1 / -1;
			grid-row: 2;
		}
	}
</style>
