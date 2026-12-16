<script lang="ts">
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { addStorageVolume, updateStorageVolume } from '#lib/api/client.js';
	import type { StorageSnapshot, StorageVolume, StorageVolumeInput } from '#lib/api/types.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { reserveBytes, reserveText } from '#lib/storage/storage.js';
	import { storageError } from './errors.js';

	type Props = {
		/** The volume being edited, or null to add one. */
		volume: StorageVolume | null;
		onsaved: (snapshot: StorageSnapshot) => void;
		oncancel: () => void;
	};

	let { volume, onsaved, oncancel }: Props = $props();

	const t = useTranslate(i18n);
	const formId = $props.id();
	const DEFAULT_RESERVE = 10 * 1024 ** 3;

	// The form is filled from the volume it opens with; the parent remounts it for another.
	// svelte-ignore state_referenced_locally
	let name = $state(volume?.name ?? '');
	let path = $state('');
	// svelte-ignore state_referenced_locally
	let reserve = $state(reserveText(volume ? volume.reserve_bytes : DEFAULT_RESERVE));
	let errors = $state<{ name?: string; path?: string; reserve?: string }>({});
	let saving = $state(false);
	let error = $state('');

	function validate(): StorageVolumeInput | null {
		const found: typeof errors = {};
		const bytes = reserveBytes(reserve);
		if (!name.trim()) found.name = t('storage.form.errors.name', 'Enter a name.');
		if (!volume && !path.trim().startsWith('/') && !/^[A-Za-z]:[\\/]/.test(path.trim())) {
			found.path = t('storage.form.errors.path', 'Enter the full path of a mounted folder, such as /mnt/nas/roms.');
		}
		if (bytes === null) found.reserve = t('storage.form.errors.reserve', 'Enter a number of GB from 0 to 1024.');
		errors = found;
		if (Object.keys(found).length > 0 || bytes === null) return null;
		return volume ? { name: name.trim(), reserve_bytes: bytes } : { name: name.trim(), path: path.trim(), reserve_bytes: bytes };
	}

	async function save(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (saving) return;
		const input = validate();
		if (!input) return;
		saving = true;
		error = '';
		try {
			onsaved(volume ? await updateStorageVolume(volume.id, input) : await addStorageVolume(input));
		} catch (caught) {
			error = storageError(caught, 'storage.form.errors.save', 'Failed to save the storage', t);
		} finally {
			saving = false;
		}
	}
</script>

<form class="volume-form stack" onsubmit={save} novalidate aria-labelledby={`${formId}-title`}>
	<h3 id={`${formId}-title`}>
		{volume ? t('storage.form.editTitle', 'Edit {name}', { name: volume.name }) : t('storage.form.addTitle', 'Add storage')}
	</h3>

	{#if !volume}
		<p class="hint">
			{t(
				'storage.form.addHint',
				'Mount the disk or network share on the server first (NFS, SMB or sshfs), then give its folder here. The folder must be empty. New files go to the first storage in the list with room, then the next.'
			)}
		</p>
	{/if}

	<div class="field">
		<label for={`${formId}-name`}>{t('storage.form.name', 'Name')}</label>
		<input id={`${formId}-name`} bind:value={name} maxlength="100" autocomplete="off" aria-invalid={errors.name ? 'true' : undefined} />
		{#if errors.name}<p class="field__error">{errors.name}</p>{/if}
	</div>

	{#if volume}
		<div class="field">
			<span class="field__label">{t('storage.form.path', 'Folder')}</span>
			<code class="path">{volume.path}</code>
		</div>
	{:else}
		<div class="field">
			<label for={`${formId}-path`}>{t('storage.form.path', 'Folder')}</label>
			<input
				id={`${formId}-path`}
				bind:value={path}
				placeholder="/mnt/nas/retroxide"
				spellcheck="false"
				autocomplete="off"
				aria-invalid={errors.path ? 'true' : undefined}
			/>
			{#if errors.path}<p class="field__error">{errors.path}</p>{/if}
		</div>
	{/if}

	<div class="field">
		<label for={`${formId}-reserve`}>{t('storage.form.reserve', 'Keep free (GB)')}</label>
		<input
			id={`${formId}-reserve`}
			bind:value={reserve}
			inputmode="decimal"
			autocomplete="off"
			aria-describedby={`${formId}-reserve-hint`}
			aria-invalid={errors.reserve ? 'true' : undefined}
		/>
		<p class="hint" id={`${formId}-reserve-hint`}>
			{t('storage.form.reserveHint', 'New files go elsewhere once less than this is free.')}
		</p>
		{#if errors.reserve}<p class="field__error">{errors.reserve}</p>{/if}
	</div>

	{#if error}<p class="message message--error" role="alert">{error}</p>{/if}

	<div class="actions">
		<ActionButton type="submit" disabled={saving}>
			{saving ? t('common.status.saving', 'Saving...') : volume ? t('storage.form.save', 'Save') : t('storage.form.add', 'Add storage')}
		</ActionButton>
		<ActionButton variant="secondary" onclick={oncancel}>{t('storage.form.cancel', 'Cancel')}</ActionButton>
	</div>
</form>

<style>
	.volume-form {
		--layout-gap: 1rem;
		padding-top: 1rem;
		border-top: 2px solid var(--pixel-divider);
	}

	h3 {
		margin: 0;
		font-size: 0.65rem;
	}

	.field {
		display: grid;
		gap: 0.4rem;
	}

	label,
	.field__label {
		font-size: 0.55rem;
	}

	input {
		width: 100%;
		min-width: 0;
		min-height: 2.4rem;
		padding: 0.6rem 0.75rem;
		border: 0;
		border-radius: 0.5rem;
		background: var(--pixel-field);
		color: var(--pixel-text);
		font-family: ui-monospace, monospace;
		font-size: 0.7rem;
	}

	input:focus-visible {
		outline: 2px solid var(--pixel-focus);
		outline-offset: 2px;
	}

	.path {
		font-size: 0.6rem;
		overflow-wrap: anywhere;
	}

	.hint {
		margin: 0;
		font-size: 0.45rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.field__error,
	.message--error {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.6;
		color: var(--pixel-danger-text);
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.6rem;
	}
</style>
