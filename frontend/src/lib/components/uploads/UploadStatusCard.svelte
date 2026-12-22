<script lang="ts">
	import { resolve } from '$app/paths';
	import type { UploadState, UploadStatusResponse } from '#lib/api/types.js';
	import { biosLibraryLink, uploadResultLabel } from '#lib/bios/panel.js';
	import { getUploadProcessingErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	let { upload }: { upload: UploadStatusResponse } = $props();

	const t = useTranslate(i18n);
	const STATE_LABELS: Record<UploadState, [key: string, fallback: string]> = {
		// An upload is waiting only until its first job starts, which it shows as processing.
		pending: ['uploads.status.processing', 'Processing upload...'],
		processing: ['uploads.status.processing', 'Processing upload...'],
		completed: ['uploads.status.completed', 'Completed'],
		failed: ['uploads.status.failed', 'Failed']
	};
	const stateLabel = $derived(t(...STATE_LABELS[upload.status]));
	const bios = $derived(upload.bios ? uploadResultLabel(upload.bios) : null);
</script>

<section class="status-card" aria-live="polite">
	<p>{t('uploads.messages.id', 'Upload ID: {uploadId}', { uploadId: upload.upload_id })}</p>
	<p>{t('uploads.messages.status', 'Status: {status}', { status: stateLabel })}</p>

	{#if upload.bios && bios}
		<p>
			<a href={`${resolve('/')}${biosLibraryLink(upload.bios.platform).slice(1)}`}>
				{bios.recognized && bios.details
					? t('uploads.messages.biosAdded', 'Added as {platform} BIOS ({details})', { platform: bios.platform, details: bios.details })
					: bios.recognized
						? t('uploads.messages.biosAddedPlain', 'Added as {platform} BIOS', { platform: bios.platform })
						: t('uploads.messages.biosUnrecognized', 'Added as {platform} BIOS (not recognized)', { platform: bios.platform })}
			</a>
		</p>
	{/if}

	{#if upload.rom_id}
		<p><a href={resolve('/rom/[rom_id]', { rom_id: upload.rom_id })}>{t('uploads.messages.openRom', 'Open ROM')}</a></p>
	{/if}

	{#if upload.error}
		<p class="message">
			{t('uploads.messages.error', 'Error: {error}', { error: getUploadProcessingErrorMessage(upload.error, t) })}
		</p>
	{/if}
</section>

<style>
	.status-card {
		font-size: 0.55rem;
		line-height: 1.6;
		overflow-wrap: anywhere;
		display: grid;
		gap: 0.75rem;
		min-width: 0;
		padding: 1rem;
		border-left: 0.35rem solid var(--pixel-panel-strong);
		background: var(--pixel-surface);
	}

	.status-card p {
		margin: 0;
	}

	.message {
		margin: 0;
		padding: 0.75rem 0.85rem;
		border: 2px solid var(--pixel-danger-text);
		background: var(--pixel-danger-bg);
		color: var(--pixel-danger-soft);
	}
</style>
