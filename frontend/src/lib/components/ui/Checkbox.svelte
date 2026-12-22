<script lang="ts">
	import { Checkbox } from 'bits-ui';

	// Name it with a <label> around it, or aria-label.
	type Props = {
		checked: boolean;
		/** Called with the new state, after checked changes. */
		onchange?: (checked: boolean) => void;
		disabled?: boolean;
		name?: string;
		value?: string;
		id?: string;
		'aria-label'?: string;
		'aria-describedby'?: string;
	};

	let { checked = $bindable(), onchange, disabled = false, name, value, id, ...aria }: Props = $props();
</script>

<Checkbox.Root
	bind:checked={() => checked, (next) => { checked = next; onchange?.(next); }}
	{disabled}
	{name}
	{value}
	{id}
	{...aria}
	class="pixel-checkbox"
>
	{#snippet children({ checked: on })}
		{#if on}<svg viewBox="0 0 8 8" width="10" height="10" aria-hidden="true"><path d="M1 4l2 2 4-5" fill="none" stroke="currentColor" stroke-width="1.6" /></svg>{/if}
	{/snippet}
</Checkbox.Root>
