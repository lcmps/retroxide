<script lang="ts">
	import { Progress } from 'bits-ui';

	// Name it with aria-label or aria-labelledby.
	type Props = {
		/** How far along, out of max; null shows activity with no amount, for steps that have none. */
		value: number | null;
		max?: number;
		id?: string;
		'aria-label'?: string;
		'aria-labelledby'?: string;
	};

	let { value, max = 100, id, ...aria }: Props = $props();
	const fill = $derived(value === null ? null : Math.min(100, Math.max(0, (value / max) * 100)));
</script>

<Progress.Root {value} {max} {id} {...aria} class="pixel-progress">
	<span class={['pixel-progress__fill', fill === null && 'pixel-progress__fill--busy']} style:width={fill === null ? null : `${fill}%`}></span>
</Progress.Root>
