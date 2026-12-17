<script lang="ts">
	import { Dialog } from 'bits-ui';
	import { untrack } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import TextInput from '#lib/components/TextInput.svelte';
	import { downloadSelection, previewSelection, runBulkAction } from '#lib/api/client.js';
	import type { BulkPreview, BulkResult, BulkSkipCode, Library, RomSelection } from '#lib/api/types.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { formatBytes } from '#lib/helpers/format.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { skippedByReason, TYPED_DELETE_THRESHOLD } from '#lib/library/selection.svelte.js';
	import type { SelectionBarAction } from './SelectionBar.svelte';

	type Props = {
		open: boolean;
		action: SelectionBarAction;
		/** How many ROMs the page shows as selected. */
		count: number;
		selection: RomSelection;
		/** The libraries ROMs can be added to. */
		libraries?: Library[];
		/** The library whose view the selection was made in: removing takes ROMs out of it, and adding offers the others. */
		currentLibrary?: Library | null;
		/** Called once an action has run (not for a download), with what it did. */
		onfinished?: (action: SelectionBarAction, result: BulkResult) => void;
	};

	let { open = $bindable(), action, count, selection, libraries = [], currentLibrary = null, onfinished }: Props = $props();

	/** The libraries the selection can be added to: every one but the one it is shown in. */
	const targets = $derived(libraries.filter((library) => library.library_id !== currentLibrary?.library_id));
	let target = $state('');

	const t = useTranslate(i18n);
	let preview = $state<BulkPreview | null>(null);
	let result = $state<BulkResult | null>(null);
	let error = $state('');
	let running = $state(false);
	let typed = $state('');
	/** The count as the dialog opened: the page clears its selection once an action is done. */
	let shownCount = $state(0);
	let generation = 0;

	// Each opening starts over and asks the server what the selection covers.
	$effect(() => {
		if (!open) return;
		untrack(() => void load());
	});

	async function load(): Promise<void> {
		const current = ++generation;
		shownCount = count;
		preview = null;
		result = null;
		error = '';
		typed = '';
		target = targets.length === 1 ? targets[0].library_id : '';
		try {
			const loaded = await previewSelection(selection);
			if (current === generation) preview = loaded;
		} catch (cause) {
			if (current === generation) error = getErrorMessage(cause, 'library.bulk.errors.preview', "Couldn't check the selection", t);
		}
	}

	const roms = $derived(preview?.roms ?? 0);
	const needsTyping = $derived(action === 'delete' && roms > TYPED_DELETE_THRESHOLD);
	const confirmable = $derived(
		preview !== null &&
			!running &&
			roms > 0 &&
			!(action === 'compress' && preview.compressible === 0) &&
			!(action === 'dat_name' && preview.dat_names === 0) &&
			!(action === 'library_add' && !target) &&
			!(action === 'library_remove' && !currentLibrary) &&
			!(needsTyping && typed.trim() !== String(roms))
	);

	const title = $derived.by(() => {
		const count = shownCount;
		const values = { count };
		if (result) return t('library.bulk.result.title', 'Finished');
		switch (action) {
			case 'download':
				return count === 1 ? t('library.bulk.confirm.download.one', 'Download 1 ROM as a zip?') : t('library.bulk.confirm.download.other', 'Download {count} ROMs as a zip?', values);
			case 'rescrape':
				return count === 1 ? t('library.bulk.confirm.rescrape.one', 'Fetch metadata for 1 ROM?') : t('library.bulk.confirm.rescrape.other', 'Fetch metadata for {count} ROMs?', values);
			case 'dat_name':
				return count === 1 ? t('library.bulk.confirm.datName.one', 'Name 1 ROM after its DAT game?') : t('library.bulk.confirm.datName.other', 'Name {count} ROMs after their DAT games?', values);
			case 'compress':
				return count === 1 ? t('library.bulk.confirm.compress.one', 'Compress the discs of 1 ROM?') : t('library.bulk.confirm.compress.other', 'Compress the discs of {count} ROMs?', values);
			case 'delete':
				return count === 1 ? t('library.bulk.confirm.delete.one', 'Delete 1 ROM?') : t('library.bulk.confirm.delete.other', 'Delete {count} ROMs?', values);
			case 'library_add':
				return count === 1 ? t('library.bulk.confirm.libraryAdd.one', 'Add 1 ROM to a library?') : t('library.bulk.confirm.libraryAdd.other', 'Add {count} ROMs to a library?', values);
			case 'library_remove': {
				const named = { count, library: currentLibrary?.name ?? '' };
				return count === 1 ? t('library.bulk.confirm.libraryRemove.one', 'Remove 1 ROM from {library}?', named) : t('library.bulk.confirm.libraryRemove.other', 'Remove {count} ROMs from {library}?', named);
			}
		}
	});

	const description = $derived.by(() => {
		if (!preview) return '';
		const values = { roms: preview.roms, discs: preview.discs, size: formatBytes(preview.bytes, i18n.locale), compressible: preview.compressible, named: preview.dat_names };
		switch (action) {
			case 'download':
				return t('library.bulk.describe.download', '{roms} ROMs, {discs} discs, about {size}. Each platform gets its own folder.', values);
			case 'rescrape':
				return t('library.bulk.describe.rescrape', 'Missing details and artwork are filled in, in the background. Titles you edited are kept.', values);
			case 'dat_name':
				return preview.dat_names === 0
					? t('library.bulk.describe.datNameNone', 'None of the selected ROMs has a verified DAT name it does not already carry.')
					: t('library.bulk.describe.datName', '{named} ROMs are renamed after the game their file was verified as, without its tags. An empty region or version is filled in from the DAT; ones you set are kept.', values);
			case 'compress':
				return preview.compressible === 0
					? t('library.bulk.describe.compressNone', 'None of the selected discs can be compressed, or they are already waiting to be.')
					: t('library.bulk.describe.compress', '{compressible} discs are compressed to CHD in the background. The originals stay until each CHD is checked.', values);
			case 'delete':
				return t('library.bulk.describe.delete', '{roms} ROMs, {discs} discs and {size} are deleted for good.', values);
			case 'library_add':
				return targets.length === 0
					? t('library.bulk.describe.libraryAddNone', 'There is no library to add them to yet. Make one on the Libraries page.')
					: t('library.bulk.describe.libraryAdd', '{roms} ROMs are added to the library you pick. Ones already in it stay as they are.', values);
			case 'library_remove':
				return t('library.bulk.describe.libraryRemove', '{roms} ROMs leave this library. They stay in your catalog and in any other library.', values);
		}
	});

	const confirmLabel = $derived.by(() => {
		switch (action) {
			case 'delete':
				return t('library.bulk.actions.delete', 'Delete');
			case 'download':
				return t('library.bulk.actions.download', 'Download zip');
			case 'compress':
				return t('library.bulk.actions.compress', 'Compress');
			case 'rescrape':
				return t('library.bulk.actions.rescrape', 'Fetch metadata');
			case 'dat_name':
				return t('library.bulk.actions.datName', 'Use DAT names');
			case 'library_add':
				return t('library.bulk.add', 'Add');
			case 'library_remove':
				return t('library.bulk.remove', 'Remove');
		}
	});

	function reason(code: BulkSkipCode): string {
		switch (code) {
			case 'not_found':
				return t('library.bulk.skipped.notFound', 'no longer available');
			case 'not_compressible':
				return t('library.bulk.skipped.notCompressible', 'nothing to compress');
			case 'already_requested':
				return t('library.bulk.skipped.alreadyRequested', 'already waiting');
			case 'not_in_library':
				return t('library.bulk.skipped.notInLibrary', 'not in the library');
			case 'not_verified':
				return t('library.bulk.skipped.notVerified', 'not verified against a DAT');
			case 'already_named':
				return t('library.bulk.skipped.alreadyNamed', 'already has its DAT name');
			case 'failed':
				return t('library.bulk.skipped.failed', 'failed (the server log says why)');
		}
	}

	async function confirm(): Promise<void> {
		running = true;
		error = '';
		try {
			if (action === 'download') {
				await downloadSelection(selection);
				open = false;
				return;
			}
			// Only the library actions name a library.
			const libraryId = action === 'library_add' ? target : action === 'library_remove' ? currentLibrary?.library_id : undefined;
			result = libraryId ? await runBulkAction(action, selection, libraryId) : await runBulkAction(action, selection);
			onfinished?.(action, result);
		} catch (cause) {
			error = getErrorMessage(cause, 'library.bulk.errors.action', "Couldn't finish. Some ROMs may already be done.", t);
		} finally {
			running = false;
		}
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Portal>
		<Dialog.Overlay class="bulk-dialog-overlay" />
		<Dialog.Content class="bulk-dialog">
			<Dialog.Title class="bulk-dialog-title">{title}</Dialog.Title>
			{#if result}
				<div class="bulk-dialog-body" role="status">
					<p>{t('library.bulk.result.done', 'Done for {count}.', { count: result.done })}</p>
					{#if result.skipped.length > 0}
						<ul>
							{#each skippedByReason(result) as [code, skipped] (code)}
								<li>{t('library.bulk.result.skipped', 'Skipped {count}: {reason}', { count: skipped, reason: reason(code) })}</li>
							{/each}
						</ul>
					{/if}
				</div>
				<div class="bulk-dialog-actions">
					<ActionButton type="button" onclick={() => (open = false)}>{t('common.actions.close', 'Close')}</ActionButton>
				</div>
			{:else}
				<Dialog.Description class="bulk-dialog-body">
					{#if preview}
						{description}
						{#if preview.skipped > 0}
							{' '}{t('library.bulk.describe.skipped', '{count} of the selected ROMs are no longer available and are left out.', { count: preview.skipped })}
						{/if}
					{:else if !error}
						{t('library.bulk.checking', 'Checking the selection…')}
					{/if}
				</Dialog.Description>
				{#if action === 'library_add' && targets.length > 0}
					<label class="bulk-dialog-typed">
						<span>{t('library.bulk.library', 'Library')}</span>
						<select bind:value={target} disabled={running}>
							{#if targets.length > 1}<option value="" disabled>{t('library.bulk.pickLibrary', 'Pick a library')}</option>{/if}
							{#each targets as library (library.library_id)}
								<option value={library.library_id}>{library.name}</option>
							{/each}
						</select>
					</label>
				{/if}
				{#if needsTyping}
					<label class="bulk-dialog-typed">
						<span>{t('library.bulk.typeCount', 'Type {count} to confirm', { count: roms })}</span>
						<TextInput bind:value={typed} inputmode="numeric" autocomplete="off" disabled={running} />
					</label>
				{/if}
				{#if error}<p class="bulk-dialog-error" role="alert">{error}</p>{/if}
				<div class="bulk-dialog-actions">
					<ActionButton type="button" variant="secondary" disabled={running} onclick={() => (open = false)}>
						{t('common.actions.cancel', 'Cancel')}
					</ActionButton>
					<ActionButton type="button" variant={action === 'delete' ? 'danger' : 'primary'} disabled={!confirmable} onclick={() => void confirm()}>
						{confirmLabel}
					</ActionButton>
				</div>
			{/if}
		</Dialog.Content>
	</Dialog.Portal>
</Dialog.Root>

<style>
	:global(.bulk-dialog-overlay) {
		position: fixed;
		inset: 0;
		z-index: 50;
		background: rgb(0 0 0 / 75%);
	}

	:global(.bulk-dialog) {
		position: fixed;
		inset: 50% auto auto 50%;
		transform: translate(-50%, -50%);
		z-index: 51;
		width: min(34rem, calc(100% - 2rem));
		padding: 1.5rem;
		border-radius: 0.4rem;
		background: var(--pixel-window, var(--pixel-panel));
		color: var(--pixel-text);
		box-shadow: var(--pixel-window-frame, none);
	}

	:global(.bulk-dialog-title) {
		margin: 0;
		font-size: 0.85rem;
		line-height: 1.6;
	}

	:global(.bulk-dialog-body) {
		margin: 1rem 0;
		font-size: 0.6rem;
		line-height: 1.8;
	}

	.bulk-dialog-body ul {
		margin: 0.5rem 0 0;
		padding-left: 1.2rem;
	}

	.bulk-dialog-typed {
		display: grid;
		gap: 0.4rem;
		margin-bottom: 1rem;
		font-size: 0.6rem;
	}

	.bulk-dialog-typed :global(.text-input) {
		box-shadow: inset 0 0 0 2px var(--pixel-border, currentColor);
	}

	.bulk-dialog-error {
		margin: 0 0 1rem;
		color: var(--pixel-danger, #e06c5a);
		font-size: 0.6rem;
	}

	.bulk-dialog-actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: 0.75rem;
	}
</style>
