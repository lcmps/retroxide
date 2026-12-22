<script lang="ts">
	import { Tooltip, type TooltipTriggerProps } from 'bits-ui';

	// A button, or with a child snippet any element, that shows text about itself on hover and
	// focus, in place of a title attribute, which neither touch nor keyboard users get. The
	// trigger merges its own handlers with the ones passed, such as onclick.
	type Props = TooltipTriggerProps & {
		hint: string;
		side?: 'top' | 'bottom' | 'left' | 'right';
	};

	let { hint, side = 'top', ref = $bindable(null), ...trigger }: Props = $props();
</script>

<!-- Its own provider lets a hint work wherever it is rendered, tests included. -->
<Tooltip.Provider delayDuration={300}>
	<Tooltip.Root>
		<Tooltip.Trigger bind:ref {...trigger} />
		<Tooltip.Portal>
			<Tooltip.Content class="pixel-hint" {side} sideOffset={6} collisionPadding={8}>{hint}</Tooltip.Content>
		</Tooltip.Portal>
	</Tooltip.Root>
</Tooltip.Provider>
