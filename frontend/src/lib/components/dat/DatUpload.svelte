<script lang="ts">
	import Select from '#lib/components/ui/Select.svelte';
	import { onMount } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { listPlatformCatalog, uploadDat } from '#lib/api/client.js';
	import { ApiClientError } from '#lib/api/errors.js';
	import type { DatFile, Platform } from '#lib/api/types.js';
	import { getValidationAwareErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		onuploaded: (file: DatFile) => void;
	};

	let { onuploaded }: Props = $props();

	const t = useTranslate(i18n);
	/** What the server accepts, as DAT-o-MATIC and redump.org serve DATs. */
	const MAX_BYTES = 128 * 1024 * 1024;

	let catalog = $state<Platform[]>([]);
	let file = $state<File | null>(null);
	/** Empty lets the server tell the platform from the DAT's name. */
	let platform = $state('');
	let sending = $state(false);
	let error = $state('');
	/** Set when the server could not tell the platform, so one must be chosen. */
	let needsPlatform = $state(false);
	let input = $state<HTMLInputElement>();

	onMount(() => {
		void listPlatformCatalog()
			.then((loaded) => (catalog = [...loaded].sort((a, b) => a.name.localeCompare(b.name))))
			.catch(() => {
				// Without the list the server still tells the platform from the DAT.
			});
	});

	function choose(event: Event & { currentTarget: HTMLInputElement }): void {
		file = event.currentTarget.files?.[0] ?? null;
		error = '';
		needsPlatform = false;
	}

	async function send(): Promise<void> {
		if (!file || sending) return;
		if (file.size > MAX_BYTES) {
			error = t('dat.upload.tooLarge', 'A DAT can be at most 128 MB.');
			return;
		}
		if (needsPlatform && !platform) {
			error = t('dat.upload.choosePlatform', 'Choose the platform this DAT is for.');
			return;
		}
		sending = true;
		error = '';
		try {
			const uploaded = await uploadDat(file, platform || undefined);
			file = null;
			platform = '';
			needsPlatform = false;
			if (input) input.value = '';
			onuploaded(uploaded);
		} catch (caught) {
			if (caught instanceof ApiClientError && caught.code === 'platform_required') {
				needsPlatform = true;
				error = t('dat.upload.choosePlatform', 'Choose the platform this DAT is for.');
			} else if (caught instanceof ApiClientError && caught.code === 'validation_error' && caught.message) {
				error = caught.message;
			} else {
				error = getValidationAwareErrorMessage(caught, 'dat.upload.error', 'Failed to upload the DAT', t);
			}
		} finally {
			sending = false;
		}
	}
</script>

<form class="dat-upload" onsubmit={(event) => { event.preventDefault(); void send(); }}>
	<label class="field">
		<span>{t('dat.upload.file', 'DAT file (.dat, .xml or .zip)')}</span>
		<input bind:this={input} type="file" accept=".dat,.xml,.zip" onchange={choose} disabled={sending} />
	</label>
	<label class="field">
		<span>{t('dat.upload.platform', 'Platform')}</span>
		<Select
			bind:value={platform}
			disabled={sending}
			aria-invalid={needsPlatform && !platform}
			items={[{ value: '', label: t('dat.upload.platformGuess', "Tell from the DAT's name") }, ...catalog.map((entry) => ({ value: entry.key, label: entry.name }))]}
		/>
	</label>
	<ActionButton type="submit" disabled={!file || sending} aria-busy={sending}>
		{sending ? t('dat.upload.sending', 'Uploading...') : t('dat.upload.submit', 'Upload DAT')}
	</ActionButton>
	{#if error}<p class="dat-upload__error" role="alert">{error}</p>{/if}
</form>

<style>
	.dat-upload {
		display: flex;
		flex-wrap: wrap;
		align-items: end;
		gap: 0.75rem 1rem;
	}

	.field {
		display: grid;
		gap: 0.4rem;
		min-width: min(100%, 11rem);
	}

	.field span {
		font-size: 0.5rem;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--pixel-muted);
	}

	.field input,
	.field :global(.pixel-select) {
		font-size: 0.6rem;
	}

	.field :global(.pixel-select:has([aria-invalid='true'])),
	.field :global(.pixel-select[aria-invalid='true']) {
		border-color: var(--pixel-danger-text);
	}

	.dat-upload__error {
		flex-basis: 100%;
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.7;
		color: var(--pixel-danger-text);
	}
</style>
