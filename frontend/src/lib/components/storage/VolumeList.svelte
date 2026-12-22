<script lang="ts">
	import ActionButton from '#lib/components/ActionButton.svelte';
	import ConfirmDialog from '#lib/components/ui/ConfirmDialog.svelte';
	import type { StorageVolume } from '#lib/api/types.js';
	import { formatBytes } from '#lib/helpers/format.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { drainStatus, offlineReason } from '#lib/storage/storage.js';
	import VolumeBar from './VolumeBar.svelte';

	type Props = {
		volumes: StorageVolume[];
		/** True while a change is being sent; the buttons wait for it. */
		busy: boolean;
		onedit: (volume: StorageVolume) => void;
		onmove: (volume: StorageVolume, position: number) => void;
		ondrain: (volume: StorageVolume) => void;
		onundrain: (volume: StorageVolume) => void;
		onremove: (volume: StorageVolume) => void;
	};

	let { volumes, busy, onedit, onmove, ondrain, onundrain, onremove }: Props = $props();

	const t = useTranslate(i18n);
	/** The volume asking to confirm its removal, or its emptying. */
	let confirming = $state<StorageVolume | null>(null);
	let draining = $state<StorageVolume | null>(null);

	const several = $derived(volumes.length > 1);

	function removable(volume: StorageVolume): boolean {
		return !volume.main && volume.online && (volume.drain?.done === true || (volume.measured && volume.files === 0));
	}
</script>

<ol class="volumes">
	{#each volumes as volume, index (volume.id)}
		<li class="volume stack" aria-labelledby={`volume-${volume.id}`}>
			<div class="volume__header">
				<h3 id={`volume-${volume.id}`}>{volume.name}</h3>
				{#if volume.main}<span class="badge">{t('storage.volume.main', 'Main')}</span>{/if}
				{#if !volume.online}
					<span class="badge badge--danger">⚠ {t('storage.volume.offline', 'Offline')}</span>
				{:else if volume.state === 'draining'}
					<span class="badge">{t('storage.volume.draining', 'Emptying')}</span>
				{/if}
			</div>
			<code class="volume__path">{volume.path}</code>

			{#if !volume.online}
				<p class="message message--error">{offlineReason(volume.reason, t)}</p>
			{/if}

			{#if volume.measured}
				<VolumeBar {volume} />
				<p class="message">
					{t('storage.volume.summary', '{room} left for new files, of {total}. {files} files.', {
						room: formatBytes(volume.room_bytes, i18n.locale),
						total: formatBytes(volume.total_bytes, i18n.locale),
						files: volume.files
					})}
				</p>
			{:else if volume.online}
				<p class="message">{t('storage.volume.measuring', 'Not measured yet.')}</p>
			{/if}

			{#if volume.state === 'draining' && volume.drain}
				<p class="message" role="status">{drainStatus(volume.drain, t)}</p>
			{/if}

			<div class="actions">
				{#if several}
					<ActionButton
						variant="secondary"
						disabled={busy || index === 0}
						aria-label={t('storage.volume.moveUp', 'Move {name} up', { name: volume.name })}
						onclick={() => onmove(volume, index - 1)}>↑</ActionButton
					>
					<ActionButton
						variant="secondary"
						disabled={busy || index === volumes.length - 1}
						aria-label={t('storage.volume.moveDown', 'Move {name} down', { name: volume.name })}
						onclick={() => onmove(volume, index + 1)}>↓</ActionButton
					>
				{/if}
				<ActionButton variant="secondary" disabled={busy} onclick={() => onedit(volume)}>{t('storage.volume.edit', 'Edit')}</ActionButton>
				{#if volume.state === 'draining'}
					<ActionButton variant="secondary" disabled={busy} onclick={() => onundrain(volume)}>{t('storage.volume.undrain', 'Stop emptying')}</ActionButton>
				{:else if several}
					<ActionButton variant="secondary" disabled={busy} aria-haspopup="dialog" onclick={() => (draining = volume)}>{t('storage.volume.drain', 'Empty')}</ActionButton>
				{/if}
				{#if removable(volume)}
					<ActionButton variant="danger" disabled={busy} aria-haspopup="dialog" onclick={() => (confirming = volume)}>{t('storage.volume.remove', 'Remove')}</ActionButton>
				{/if}
			</div>
		</li>
	{/each}
</ol>

<ConfirmDialog
	bind:open={() => draining !== null, (open) => { if (!open) draining = null; }}
	title={t('storage.volume.confirmDrain', 'Move every file off {name}?', { name: draining?.name ?? '' })}
	confirmLabel={t('storage.volume.drainYes', 'Move files')}
	cancelLabel={t('storage.volume.keep', 'Keep')}
	variant="primary"
	confirmDisabled={busy}
	onconfirm={() => { const volume = draining; draining = null; if (volume) ondrain(volume); }}
/>
<ConfirmDialog
	bind:open={() => confirming !== null, (open) => { if (!open) confirming = null; }}
	title={t('storage.volume.confirmRemove', 'Remove {name}? Its folder is left as it is.', { name: confirming?.name ?? '' })}
	confirmLabel={t('storage.volume.removeYes', 'Remove')}
	cancelLabel={t('storage.volume.keep', 'Keep')}
	confirmDisabled={busy}
	onconfirm={() => { const volume = confirming; confirming = null; if (volume) onremove(volume); }}
/>

<style>
	.volumes {
		display: grid;
		gap: 1rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.volume {
		--layout-gap: 0.6rem;
		padding: 0.9rem;
		border: 2px solid var(--pixel-border);
		border-radius: 0.35rem;
		background: var(--pixel-surface, transparent);
	}

	.volume__header {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
	}

	h3 {
		margin: 0;
		font-size: 0.65rem;
	}

	.badge {
		padding: 0.2rem 0.4rem;
		border: 1px solid var(--pixel-border-strong, var(--pixel-border));
		border-radius: 0.25rem;
		font-size: 0.4rem;
		text-transform: uppercase;
	}

	.badge--danger {
		border-color: var(--pixel-danger-text);
		color: var(--pixel-danger-text);
	}

	.volume__path {
		font-size: 0.5rem;
		color: var(--pixel-muted);
		overflow-wrap: anywhere;
	}

	.message {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.6;
		color: var(--pixel-muted);
	}

	.message--error {
		color: var(--pixel-danger-text);
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
	}
</style>
