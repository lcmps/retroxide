<script lang="ts">
	import { onMount } from 'svelte';
	import ShelvesManager from '#lib/components/library/ShelvesManager.svelte';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { useTranslate } from '#lib/i18n/helpers.js';

	const t = useTranslate(i18n);

	onMount(() => void i18n.initialize());
</script>

<svelte:head>
	<title>{t('shelves.title', 'Shelves')} · Retroxide</title>
</svelte:head>

<section class="page-shell" aria-labelledby="shelves-title">
	<div class="page-layout stack">
		<h1 id="shelves-title" class="page-title">{t('shelves.title', 'Shelves')}</h1>
		<p class="page-intro">
			{t('shelves.intro', 'Your own shelves of ROMs, such as favourites or what to play next. A ROM can be on several; deleting a shelf keeps its ROMs.')}
		</p>
		<ShelvesManager />
	</div>
</section>
