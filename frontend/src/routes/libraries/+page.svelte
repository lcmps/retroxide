<script lang="ts">
	import { onMount } from 'svelte';
	import LibrariesManager from '#lib/components/library/LibrariesManager.svelte';
	import { i18n } from '#lib';
	import { useTranslate } from '#lib/i18n/helpers.js';

	const t = useTranslate(i18n);

	onMount(() => void i18n.initialize());
</script>

<svelte:head>
	<title>{t('libraries.title', 'Libraries')} · Retroxide</title>
</svelte:head>

<section class="page-shell" aria-labelledby="libraries-title">
	<div class="libraries-layout stack">
		<h1 id="libraries-title">{t('libraries.title', 'Libraries')}</h1>
		<p class="libraries-intro">
			{t('libraries.intro', 'Your own sets of ROMs, such as favourites or what to play next. A ROM can be in several; deleting a library keeps its ROMs.')}
		</p>
		<LibrariesManager />
	</div>
</section>

<style>
	h1 {
		margin: 0;
		font-size: 1.5rem;
	}

	/* Centred as a block like the other pages; text inside stays left-aligned. */
	.libraries-layout {
		width: 100%;
		max-width: 80rem;
		margin-inline: auto;
	}

	.libraries-intro {
		margin: 0;
		font-size: 0.55rem;
		line-height: 1.8;
		color: var(--pixel-muted);
	}
</style>
