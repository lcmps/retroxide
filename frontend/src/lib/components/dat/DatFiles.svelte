<script lang="ts">
	import { onMount } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import ConfirmDialog from '#lib/components/ui/ConfirmDialog.svelte';
	import { deleteDat, getDatFiles, refreshDats } from '#lib/api/client.js';
	import type { DatFile, DatListing } from '#lib/api/types.js';
	import { storageError } from '#lib/components/storage/errors.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { topics, watch } from '#lib/live/live.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import DatUpload from './DatUpload.svelte';

	type Props = {
		/** Called when a DAT finished importing or was deleted, so counts can be read again. */
		onchanged?: () => void;
	};

	let { onchanged }: Props = $props();

	const t = useTranslate(i18n);
	/** While a DAT imports and the server cannot say when it is done, the list is read again this often. */
	const REFRESH_MS = 5_000;

	let listing = $state<DatListing | null>(null);
	let loading = $state(true);
	let busy = $state(false);
	let error = $state('');
	let notice = $state('');
	let confirming = $state<DatFile | null>(null);

	const working = $derived(listing?.items.some((file) => file.state === 'pending' || file.state === 'importing') ?? false);

	onMount(() => {
		void load();
	});

	$effect(() => {
		if (!working) return;
		return watch([topics.dats], () => void load(true), { fallbackMs: REFRESH_MS });
	});

	async function load(quiet = false): Promise<void> {
		const wasWorking = working;
		try {
			listing = await getDatFiles();
			if (wasWorking && !working) onchanged?.();
		} catch (caught) {
			if (!quiet) error = storageError(caught, 'dat.files.errors.load', 'Failed to load the DATs', t);
		} finally {
			loading = false;
		}
	}

	async function act(send: () => Promise<void>, key: string, fallback: string, done: string): Promise<void> {
		if (busy) return;
		busy = true;
		error = '';
		notice = '';
		try {
			await send();
			notice = done;
			await load();
			onchanged?.();
		} catch (caught) {
			error = storageError(caught, key, fallback, t);
		} finally {
			busy = false;
			confirming = null;
		}
	}

	function stateLabel(file: DatFile): string {
		switch (file.state) {
			case 'active':
				return t('dat.files.state.active', 'In use');
			case 'pending':
				return t('dat.files.state.pending', 'Waiting to import');
			case 'importing':
				return t('dat.files.state.importing', 'Importing...');
			case 'failed':
				return t('dat.files.state.failed', 'Import failed');
			default:
				return file.state;
		}
	}

	function uploaded(file: DatFile): void {
		notice = t('dat.upload.done', 'The DAT for {platform} is being imported.', { platform: file.platform_name });
		void load();
	}
</script>

<section class="card stack" aria-labelledby="dat-files-title">
	<header class="card__header">
		<h2 id="dat-files-title">{t('dat.files.title', 'DAT files')}</h2>
		<p class="card__subtitle">
			{listing?.download === false
				? t('dat.files.subtitleOffline', "DATs are not downloaded (RETROXIDE_DAT_DOWNLOAD is off): upload one for each platform to check its ROMs.")
				: t('dat.files.subtitle', "Each platform's ROMs are checked against libretro's DAT, unless you upload a No-Intro or Redump DAT to use instead.")}
		</p>
	</header>

	{#if loading}
		<p class="state" role="status">{t('dat.files.loading', 'Loading...')}</p>
	{:else if listing}
		{#if listing.items.length > 0}
			<div class="table-scroll">
				<table>
					<thead>
						<tr>
							<th scope="col">{t('dat.files.platform', 'Platform')}</th>
							<th scope="col">{t('dat.files.dat', 'DAT')}</th>
							<th scope="col">{t('dat.files.games', 'Games')}</th>
							<th scope="col">{t('dat.files.state', 'State')}</th>
							<th scope="col"><span class="visually-hidden">{t('dat.files.actions', 'Actions')}</span></th>
						</tr>
					</thead>
					<tbody>
						{#each listing.items as file (file.id)}
							<tr>
								<td>{file.platform_name}</td>
								<td>
									<span class="source">{file.source === 'upload' ? t('dat.files.uploaded', 'Uploaded') : 'libretro'}</span>
									{file.name}{#if file.version}<span class="muted"> · {file.version}</span>{/if}
								</td>
								<td>{file.games.toLocaleString()}</td>
								<td>
									<span class={{ failed: file.state === 'failed' }}>{stateLabel(file)}</span>
									{#if file.error}<span class="reason">{file.error}</span>{/if}
								</td>
								<td>
									<div class="actions">
										{#if file.source === 'upload' || file.state === 'failed'}
											<ActionButton type="button" variant="secondary" disabled={busy} aria-haspopup="dialog" onclick={() => (confirming = file)}>
												{t('dat.files.delete', 'Delete...')}
											</ActionButton>
										{/if}
									</div>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{:else}
			<p class="state">{t('dat.files.none', 'No DAT has been imported yet.')}</p>
		{/if}

		{#if listing.missing.length > 0}
			<div class="stack missing">
				<h3>{t('dat.files.missingTitle', 'Platforms without a DAT')}</h3>
				<ul>
					{#each listing.missing as entry (entry.platform)}
						<li>
							{entry.platform_name}
							<span class="muted">
								{entry.libretro && listing.download ? t('dat.files.missingLibretro', 'downloading from libretro') : t('dat.files.missingUpload', 'upload one to check its ROMs')}
							</span>
						</li>
					{/each}
				</ul>
			</div>
		{/if}

		<div class="tools">
			<DatUpload onuploaded={uploaded} />
			{#if listing.download}
				<ActionButton type="button" variant="secondary" disabled={busy} aria-busy={busy} onclick={() => void act(refreshDats, 'dat.files.errors.refresh', 'Failed to check for updates', t('dat.files.refreshing', 'Checking libretro for newer DATs; they import in the background.'))}>
					{t('dat.files.refresh', 'Check for updates')}
				</ActionButton>
			{/if}
		</div>
	{/if}

	{#if notice}<p class="notice" role="status">{notice}</p>{/if}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
</section>

<ConfirmDialog
	bind:open={() => confirming !== null, (next) => { if (!next) confirming = null; }}
	title={t('dat.files.deleteTitle', 'Delete {name}?', { name: confirming?.name ?? '' })}
	description={confirming?.state === 'active' && listing?.download ? t('dat.files.deleteHint', "Delete it; the platform goes back to libretro's DAT") : undefined}
	confirmLabel={t('dat.files.confirmDelete', 'Delete')}
	busy={busy}
	onconfirm={() => { const file = confirming; if (file) void act(() => deleteDat(file.id), 'dat.files.errors.delete', 'Failed to delete the DAT', t('dat.files.deleted', 'DAT deleted.')); }}
/>

<style>
	.card {
		--layout-gap: 1.25rem;
		min-width: 0;
		padding: 1.25rem;
		border: 2px solid var(--pixel-window-border, var(--pixel-border));
		border-radius: 0.35rem;
		background: var(--pixel-window, var(--pixel-panel));
		box-shadow: var(--pixel-window-frame, none);
	}

	.card__header {
		display: grid;
		gap: 0.6rem;
	}

	h2 {
		margin: 0;
		font-size: 0.85rem;
	}

	h3 {
		margin: 0;
		font-size: 0.6rem;
	}

	.card__subtitle,
	.state,
	.notice,
	.error {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.table-scroll {
		overflow-x: auto;
	}

	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.55rem;
	}

	th {
		padding: 0.35rem 0.5rem;
		border-bottom: 2px solid var(--pixel-panel-strong);
		font-weight: normal;
		text-align: left;
		color: var(--pixel-muted);
	}

	td {
		padding: 0.45rem 0.5rem;
		border-bottom: 1px solid var(--pixel-divider-subtle);
		vertical-align: middle;
		line-height: 1.6;
	}

	.source {
		display: inline-block;
		margin-inline-end: 0.4rem;
		padding: 0.15rem 0.4rem;
		border: 1px solid var(--pixel-border);
		font-size: 0.45rem;
		color: var(--pixel-muted);
	}

	.muted {
		color: var(--pixel-muted);
	}

	.failed,
	.error {
		color: var(--pixel-danger-text);
	}

	.reason {
		display: block;
		margin-top: 0.3rem;
		color: var(--pixel-muted);
		overflow-wrap: anywhere;
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: 0.5rem;
	}

	.missing {
		--layout-gap: 0.6rem;
		padding-top: 1rem;
		border-top: 2px solid var(--pixel-divider);
	}

	.missing ul {
		margin: 0;
		padding-inline-start: 1rem;
		font-size: 0.55rem;
		line-height: 1.8;
	}

	.tools {
		display: flex;
		flex-wrap: wrap;
		align-items: end;
		justify-content: space-between;
		gap: 1rem;
		padding-top: 1rem;
		border-top: 2px solid var(--pixel-divider);
	}

	.visually-hidden {
		position: absolute;
		width: 1px;
		height: 1px;
		padding: 0;
		margin: -1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
		border: 0;
	}
</style>
