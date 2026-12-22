<script lang="ts">
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import ProgressBar from '#lib/components/ui/ProgressBar.svelte';

	/** Transfer progress as a percentage from 0 to 100. */
	let { percent }: { percent: number } = $props();

	const t = useTranslate(i18n);
	const id = $props.id();
</script>

<div class="progress-block" aria-live="polite">
	<span id={id} class="progress-block__label">{t('uploads.progress.label', 'Upload progress')}</span>
	<ProgressBar aria-labelledby={id} value={percent} />
	<span>{percent}%</span>
</div>

<style>
	.progress-block {
		font-size: 0.55rem;
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		align-items: center;
		gap: 0.75rem;
		min-width: 0;
	}

	.progress-block__label {
		grid-column: 1 / -1;
	}

	@media (max-width: 640px) {
		.progress-block {
			grid-template-columns: minmax(0, 1fr);
		}

		.progress-block__label {
			grid-column: auto;
		}

		span:last-child {
			justify-self: end;
		}
	}
</style>
