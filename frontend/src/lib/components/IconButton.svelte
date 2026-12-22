<script lang="ts">
	import Hint from '#lib/components/ui/Hint.svelte';
	import type { HTMLButtonAttributes } from 'svelte/elements';

	type Props = Omit<HTMLButtonAttributes, 'children'> & {
		icon: string;
		label: string;
		activeIcon?: string;
		active?: boolean;
	};

	let {
		icon,
		label,
		activeIcon,
		active = false,
		class: className = '',
		type = 'button',
		disabled = false,
		...rest
	}: Props = $props();

	// The trigger's types are bits-ui's own; these attributes are a button's, which it takes as they are.
	const triggerRest = $derived(rest as Record<string, unknown>);
</script>

<!-- An icon alone says little, so its name is shown on hover and focus too. -->
<Hint hint={label} {type} {disabled} aria-label={label} class={`icon-button ${className}`.trim()} {...triggerRest}>
	<img src={active && activeIcon ? activeIcon : icon} alt="" aria-hidden="true" />
</Hint>

<style>
	:global(.icon-button) {
		display: inline-grid;
		place-items: center;
		width: 2.5rem;
		height: 2.5rem;
		min-width: 2.5rem;
		min-height: 2.5rem;
		font-size: 0;
		padding: 0;
		border: 0;
		background: transparent;
		cursor: pointer;
	}

	:global(.icon-button img) {
		display: block;
		width: 100%;
		height: 100%;
		object-fit: contain;
		image-rendering: pixelated;
	}

	:global(.icon-button:disabled) {
		opacity: 0.5;
		cursor: not-allowed;
	}
</style>
