<script lang="ts">
	import { Button } from 'bits-ui';
	import Hint from '#lib/components/ui/Hint.svelte';
	import type { Snippet } from 'svelte';
	import type { HTMLButtonAttributes } from 'svelte/elements';

	type Props = Omit<HTMLButtonAttributes, 'children'> & {
		children?: Snippet;
		variant?: 'primary' | 'secondary' | 'danger';
		/** Shown on hover and focus. */
		hint?: string;
	};

	let {
		children,
		class: className = '',
		variant = 'primary',
		type = 'button',
		disabled = false,
		hint,
		...rest
	}: Props = $props();

	// The trigger's types are bits-ui's own; these attributes are a button's, which it takes as they are.
	const triggerRest = $derived(rest as Record<string, unknown>);
</script>

{#if hint}
	<Hint {hint} {type} {disabled} class={`action-button action-button--${variant} ${className}`.trim()} {...triggerRest}>
		{@render children?.()}
	</Hint>
{:else}
	<Button.Root {type} {disabled} class={`action-button action-button--${variant} ${className}`.trim()} {...rest}>
		{@render children?.()}
	</Button.Root>
{/if}

<style>
	:global(.action-button) {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 9rem;
		min-height: 2rem;
		padding: 0.7rem 1rem;
		border: 0;
		border-radius: 0.4rem;
		font-size: 0.55rem;
		font-weight: 400;
		text-transform: uppercase;
		cursor: pointer;
		box-shadow: inset -2px -2px 0 rgba(0, 0, 0, 0.18);
		transition: opacity 120ms ease, border-color 120ms ease;
	}

	/* A theme may draw primary buttons like its windows; see --pixel-button in pixel.css. */
	:global(.action-button--primary) {
		background: var(--pixel-button, var(--pixel-accent));
		color: var(--pixel-on-button, var(--pixel-on-accent));
		box-shadow: var(--pixel-button-frame, inset -2px -2px 0 rgba(0, 0, 0, 0.18));
	}

	:global(.action-button--secondary) {
		background: transparent;
		color: inherit;
	}

	:global(.action-button--danger) {
		background: var(--pixel-danger);
		border-color: var(--pixel-danger-text);
		color: var(--pixel-on-danger);
	}

	:global(.action-button:disabled) {
		opacity: 0.6;
		cursor: not-allowed;
	}
</style>
