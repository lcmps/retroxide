<script lang="ts">
	import Hint from '#lib/components/ui/Hint.svelte';
	import type { PlatformCompleteness } from '#lib/api/types.js';
	import { percent } from '#lib/dat/labels.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		items: PlatformCompleteness[];
		/** The platform whose missing games are open. */
		selected?: string;
		onselect: (platform: string) => void;
	};

	let { items, selected, onselect }: Props = $props();

	const t = useTranslate(i18n);
</script>

<ul class="completeness">
	{#each items as item (item.platform)}
		{const share = $derived(percent(item.owned, item.total))}
		<li>
			<Hint
				type="button"
				class="platform"
				aria-pressed={selected === item.platform}
				onclick={() => onselect(item.platform)}
				hint={t('collection.platform.hint', 'Show the games missing on {platform}', { platform: item.platform_name })}
			>
				<span class="platform__name">{item.platform_name}</span>
				<span class="platform__count">
					{t('collection.platform.count', '{owned} of {total} ({percent}%)', { owned: item.owned, total: item.total, percent: share })}
				</span>
				<span
					class="bar"
					role="meter"
					aria-valuemin="0"
					aria-valuemax={item.total}
					aria-valuenow={item.owned}
					aria-label={t('collection.platform.meter', '{platform}: {owned} of {total} titles', { platform: item.platform_name, owned: item.owned, total: item.total })}
				>
					<span class="bar__fill" style:width={`${share}%`}></span>
				</span>
				<span class="platform__dat">
					{item.dat.source === 'upload'
						? t('collection.platform.uploadedDat', 'Uploaded DAT: {name}', { name: item.dat.name })
						: t('collection.platform.libretroDat', 'libretro DAT: {name}', { name: item.dat.name })}
				</span>
			</Hint>
		</li>
	{/each}
</ul>

<style>
	.completeness {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 16rem), 1fr));
		align-items: start;
		gap: 1.25rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.completeness :global(.platform) {
		display: grid;
		gap: 0.6rem;
		width: 100%;
		min-height: 0;
		min-width: 0;
		padding: 1.25rem;
		border: 2px solid var(--pixel-window-border, var(--pixel-border));
		border-radius: 0.35rem;
		background: var(--pixel-window, var(--pixel-panel));
		box-shadow: var(--pixel-window-frame, none);
		color: var(--pixel-text);
		font: inherit;
		text-align: left;
		cursor: pointer;
	}

	.completeness :global(.platform:hover),
	.completeness :global(.platform[aria-pressed='true']) {
		border-color: var(--pixel-border-strong);
	}

	.completeness :global(.platform[aria-pressed='true']) {
		outline: 2px solid var(--pixel-accent);
		outline-offset: 2px;
	}

	.platform__name {
		font-size: 0.7rem;
		line-height: 1.5;
		overflow-wrap: anywhere;
	}

	.platform__count {
		font-size: 0.55rem;
	}

	.platform__dat {
		font-size: 0.5rem;
		line-height: 1.7;
		color: var(--pixel-muted);
		overflow-wrap: anywhere;
	}

	.bar {
		display: block;
		height: 0.6rem;
		border: 2px solid var(--pixel-border);
		background: var(--pixel-field, var(--pixel-panel));
		overflow: hidden;
	}

	.bar__fill {
		display: block;
		height: 100%;
		background: var(--pixel-accent);
	}
</style>
