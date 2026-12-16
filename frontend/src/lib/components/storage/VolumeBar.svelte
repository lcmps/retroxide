<script lang="ts">
	import type { StorageVolume } from '#lib/api/types.js';
	import { formatBytes } from '#lib/helpers/format.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { segmentName, volumeSegments } from '#lib/storage/storage.js';

	let { volume }: { volume: StorageVolume } = $props();

	const t = useTranslate(i18n);
	const segments = $derived(volumeSegments(volume));
	const total = $derived(segments.reduce((sum, segment) => sum + segment.bytes, 0));
	const summary = $derived(
		segments.map((segment) => `${segmentName(segment.kind, t)} ${formatBytes(segment.bytes, i18n.locale)}`).join(', ')
	);
</script>

<div class="volume-bar">
	<div class="bar" role="img" aria-label={summary}>
		{#if total > 0}
			{#each segments as segment (segment.kind)}
				{#if segment.bytes > 0}
					<span
						class={`bar__segment bar__segment--${segment.kind}`}
						style:flex-grow={segment.bytes / total}
						title={`${segmentName(segment.kind, t)}: ${formatBytes(segment.bytes, i18n.locale)}`}
					></span>
				{/if}
			{/each}
		{/if}
	</div>
	<ul class="legend">
		{#each segments as segment (segment.kind)}
			<li>
				<span class={`swatch bar__segment--${segment.kind}`} aria-hidden="true"></span>
				<span class="legend__name">{segmentName(segment.kind, t)}</span>
				<span class="legend__value">{formatBytes(segment.bytes, i18n.locale)}</span>
			</li>
		{/each}
	</ul>
</div>

<style>
	.volume-bar {
		display: grid;
		gap: 0.6rem;
	}

	.bar {
		display: flex;
		gap: 2px;
		height: 1.1rem;
		padding: 2px;
		border-radius: 0.35rem;
		background: var(--pixel-field);
		overflow: hidden;
	}

	.bar__segment {
		flex-basis: 0;
		min-width: 2px;
		border-radius: 4px;
	}

	.bar__segment--rom {
		background: var(--storage-rom, #338ced);
	}

	.bar__segment--image {
		background: var(--storage-image, #e76624);
	}

	.bar__segment--other {
		background: var(--storage-other, #00a888);
	}

	.bar__segment--free {
		background: var(--pixel-surface, transparent);
		box-shadow: inset 0 0 0 1px var(--pixel-border);
	}

	.bar__segment--reserve {
		background: repeating-linear-gradient(45deg, var(--pixel-muted) 0 2px, transparent 2px 6px);
		box-shadow: inset 0 0 0 1px var(--pixel-border);
	}

	.legend {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem 1rem;
		margin: 0;
		padding: 0;
		list-style: none;
		font-size: 0.45rem;
		color: var(--pixel-muted);
	}

	.legend li {
		display: flex;
		align-items: center;
		gap: 0.35rem;
	}

	.legend__value {
		color: var(--pixel-text);
	}

	.swatch {
		width: 0.7rem;
		height: 0.7rem;
		border-radius: 2px;
	}

	@media (forced-colors: active) {
		.bar__segment,
		.swatch {
			forced-color-adjust: none;
		}
	}
</style>
