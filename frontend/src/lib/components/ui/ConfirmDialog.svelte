<script lang="ts">
	import { AlertDialog } from 'bits-ui';
	import type { Snippet } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		open: boolean;
		title: string;
		description?: string;
		/** More of the dialog's body, such as a field the action needs, under the description. */
		children?: Snippet;
		confirmLabel: string;
		/** What the confirm button says while the action runs. */
		busyLabel?: string;
		cancelLabel?: string;
		/** The action is running: the dialog stays open and its buttons wait. */
		busy?: boolean;
		/** The action can't run yet, such as while a field it needs is empty. */
		confirmDisabled?: boolean;
		variant?: 'danger' | 'primary';
		onconfirm: () => void;
	};

	let {
		open = $bindable(),
		title,
		description,
		children,
		confirmLabel,
		busyLabel,
		cancelLabel,
		busy = false,
		confirmDisabled = false,
		variant = 'danger',
		onconfirm
	}: Props = $props();

	const t = useTranslate(i18n);
	const holdWhileBusy = (event: Event) => {
		if (busy) event.preventDefault();
	};
</script>

<AlertDialog.Root bind:open={() => open, (next) => { if (!busy) open = next; }}>
	<AlertDialog.Portal>
		<AlertDialog.Overlay class="pixel-dialog-overlay" />
		<AlertDialog.Content class="pixel-dialog" onEscapeKeydown={holdWhileBusy} onInteractOutside={holdWhileBusy}>
			<AlertDialog.Title class="pixel-dialog__title">{title}</AlertDialog.Title>
			{#if description}
				<AlertDialog.Description class="pixel-dialog__description">{description}</AlertDialog.Description>
			{/if}
			{@render children?.()}
			<div class="pixel-dialog__actions">
				<AlertDialog.Cancel disabled={busy}>
					{#snippet child({ props })}
						<ActionButton {...props} variant="secondary">{cancelLabel ?? t('common.actions.cancel', 'Cancel')}</ActionButton>
					{/snippet}
				</AlertDialog.Cancel>
				<AlertDialog.Action disabled={busy || confirmDisabled} aria-busy={busy} onclick={onconfirm}>
					{#snippet child({ props })}
						<ActionButton {...props} {variant}>{busy && busyLabel ? busyLabel : confirmLabel}</ActionButton>
					{/snippet}
				</AlertDialog.Action>
			</div>
		</AlertDialog.Content>
	</AlertDialog.Portal>
</AlertDialog.Root>
