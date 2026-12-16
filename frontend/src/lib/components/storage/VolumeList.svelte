<script lang="ts">
	import ActionButton from '#lib/components/ActionButton.svelte';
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
	let confirming = $state<string | null>(null);
	let draining = $state<string | null>(null);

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
					{#if draining === volume.id}
						<span class="confirm" role="group" aria-label={t('storage.volume.confirmDrain', 'Move every file off {name}?', { name: volume.name })}>
							<span>{t('storage.volume.confirmDrain', 'Move every file off {name}?', { name: volume.name })}</span>
							<ActionButton disabled={busy} onclick={() => { draining = null; ondrain(volume); }}>{t('storage.volume.drainYes', 'Move files')}</ActionButton>
							<ActionButton variant="secondary" onclick={() => (draining = null)}>{t('storage.volume.keep', 'Keep')}</ActionButton>
						</span>
					{:else}
						<ActionButton variant="secondary" disabled={busy} onclick={() => (draining = volume.id)}>{t('storage.volume.drain', 'Empty')}</ActionButton>
					{/if}
				{/if}
				{#if removable(volume)}
					{#if confirming === volume.id}
						<span class="confirm" role="group" aria-label={t('storage.volume.confirmRemove', 'Remove {name}? Its folder is left as it is.', { name: volume.name })}>
							<span>{t('storage.volume.confirmRemove', 'Remove {name}? Its folder is left as it is.', { name: volume.name })}</span>
							<ActionButton variant="danger" disabled={busy} onclick={() => { confirming = null; onremove(volume); }}>{t('storage.volume.removeYes', 'Remove')}</ActionButton>
							<ActionButton variant="secondary" onclick={() => (confirming = null)}>{t('storage.volume.keep', 'Keep')}</ActionButton>
						</span>
					{:else}
						<ActionButton variant="danger" disabled={busy} onclick={() => (confirming = volume.id)}>{t('storage.volume.remove', 'Remove')}</ActionButton>
					{/if}
				{/if}
			</div>
		</li>
	{/each}
</ol>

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

	.actions,
	.confirm {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
	}

	.confirm > span {
		font-size: 0.5rem;
	}
</style>
