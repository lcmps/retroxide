<script lang="ts">
	import { onMount } from 'svelte';
	import LibrariesManager from '#lib/components/library/LibrariesManager.svelte';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { useTranslate } from '#lib/i18n/helpers.js';

	const t = useTranslate(i18n);

	onMount(() => void i18n.initialize());
</script>

<svelte:head>
	<title>{t('libraries.title', 'Libraries')} · Retroxide</title>
</svelte:head>

<section class="page-shell" aria-labelledby="libraries-title">
	<div class="page-layout stack">
		<h1 id="libraries-title" class="page-title">{t('libraries.title', 'Libraries')}</h1>
		<p class="page-intro">
			{t('libraries.intro', 'Your own sets of ROMs, such as favourites or what to play next. A ROM can be in several; deleting a library keeps its ROMs.')}
		</p>
		<LibrariesManager />
	</div>
</section>
