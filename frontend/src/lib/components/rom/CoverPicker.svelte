<script lang="ts">
	import { Dialog } from 'bits-ui';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { chooseCover, listCoverOptions, resolveApiLink } from '#lib/api/client.js';
	import { ApiClientError } from '#lib/api/errors.js';
	import type { CoverOption, CoverSource, RomDetail } from '#lib/api/types.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		open: boolean;
		romId: string;
		title: string;
		/**
		 * Opened by a metadata fetch rather than by hand: with fewer than two covers to choose
		 * between, it closes again without a word.
		 */
		quiet?: boolean;
		/** Called with the ROM once a cover was chosen. */
		onchosen: (rom: RomDetail) => void;
	};

	let { open = $bindable(), romId, title, quiet = false, onchosen }: Props = $props();

	const t = useTranslate(i18n);

	/** The services' own names, which are not translated. */
	const SOURCE_NAMES: Record<CoverSource, string> = {
		hasheous: 'Hasheous',
		libretro: 'libretro',
		thegamesdb: 'TheGamesDB',
		screenscraper: 'ScreenScraper',
		wikipedia: 'Wikipedia'
	};

	let options = $state<CoverOption[]>([]);
	let loading = $state(false);
	let error = $state('');
	let selected = $state('');
	let saving = $state(false);
	/** Each option's size in pixels, once its image has loaded. */
	let sizes = $state<Record<string, string>>({});

	$effect(() => {
		if (open) void load(romId);
	});

	async function load(id: string): Promise<void> {
		loading = true;
		error = '';
		options = [];
		sizes = {};
		try {
			const listed = await listCoverOptions(id);
			if (!open || id !== romId) return;
			if (quiet && listed.item.length < 2) {
				open = false;
				return;
			}
			options = listed.item;
			selected = (listed.item.find((option) => option.current) ?? listed.item[0])?.id ?? '';
		} catch (caught) {
			if (!open || id !== romId) return;
			if (quiet) {
				open = false;
				return;
			}
			error =
				caught instanceof ApiClientError && caught.code === 'upstream_unavailable'
					? t('rom.coverPicker.unavailable', "The game databases can't be reached. Try again later.")
					: getErrorMessage(caught, 'rom.coverPicker.failed', 'Could not look for covers.', t);
		} finally {
			loading = false;
		}
	}

	async function useSelected(): Promise<void> {
		const option = options.find((candidate) => candidate.id === selected);
		if (!option || option.current) {
			open = false;
			return;
		}
		saving = true;
		error = '';
		try {
			onchosen(await chooseCover(romId, option.id));
			open = false;
		} catch (caught) {
			error = getErrorMessage(caught, 'rom.coverPicker.saveFailed', 'Could not change the cover.', t);
		} finally {
			saving = false;
		}
	}

	function label(option: CoverOption): string {
		const source = SOURCE_NAMES[option.source] ?? option.source;
		return option.region
			? t('rom.coverPicker.optionRegion', '{source}, {region}', { source, region: option.region })
			: source;
	}

	const holdWhileSaving = (event: Event) => {
		if (saving) event.preventDefault();
	};
</script>

<Dialog.Root bind:open={() => open, (next) => { if (!saving) open = next; }}>
	<Dialog.Portal>
		<Dialog.Overlay class="pixel-dialog-overlay" />
		<Dialog.Content class="pixel-dialog cover-picker" onEscapeKeydown={holdWhileSaving} onInteractOutside={holdWhileSaving}>
			<Dialog.Title class="pixel-dialog__title">{t('rom.coverPicker.title', 'Choose a cover')}</Dialog.Title>
			<Dialog.Description class="pixel-dialog__description">
				{t('rom.coverPicker.description', 'Covers the game databases have of {title}. The one in use is marked.', { title })}
			</Dialog.Description>

			{#if loading}
				<p class="cover-picker__state" role="status">{t('rom.coverPicker.loading', 'Looking for covers...')}</p>
			{:else if error}
				<p class="cover-picker__state cover-picker__state--error" role="alert">{error}</p>
			{:else if options.length === 0}
				<p class="cover-picker__state">{t('rom.coverPicker.none', 'No game database has a cover of this ROM.')}</p>
			{:else}
				<div class="cover-picker__grid" role="radiogroup" aria-label={t('rom.coverPicker.title', 'Choose a cover')}>
					{#each options as option (option.id)}
						<button
							type="button"
							role="radio"
							aria-checked={option.id === selected}
							class="cover-picker__option"
							disabled={saving}
							onclick={() => (selected = option.id)}
						>
							<span class="cover-picker__image">
								<img
									src={resolveApiLink(option.url)}
									alt=""
									decoding="async"
									onload={(event) => {
										const image = event.currentTarget as HTMLImageElement;
										sizes[option.id] = `${image.naturalWidth}×${image.naturalHeight}`;
									}}
								/>
								{#if option.current}
									<span class="cover-picker__current">{t('rom.coverPicker.current', 'In use')}</span>
								{/if}
							</span>
							<span class="cover-picker__label">{label(option)}</span>
							{#if sizes[option.id]}<span class="cover-picker__size">{sizes[option.id]}</span>{/if}
						</button>
					{/each}
				</div>
			{/if}

			<div class="pixel-dialog__actions">
				<Dialog.Close disabled={saving}>
					{#snippet child({ props })}
						<ActionButton {...props} variant="secondary">{t('common.actions.close', 'Close')}</ActionButton>
					{/snippet}
				</Dialog.Close>
				{#if options.length > 0}
					<ActionButton
						type="button"
						disabled={saving || !selected || options.find((option) => option.id === selected)?.current}
						aria-busy={saving}
						onclick={useSelected}
					>
						{saving ? t('common.status.saving', 'Saving...') : t('rom.coverPicker.use', 'Use this cover')}
					</ActionButton>
				{/if}
			</div>
		</Dialog.Content>
	</Dialog.Portal>
</Dialog.Root>

<style>
	:global(.pixel-dialog.cover-picker) {
		width: min(52rem, calc(100% - 2rem));
	}

	.cover-picker__state {
		margin: 1rem 0;
		font-size: 0.6rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.cover-picker__state--error {
		color: var(--pixel-danger-text);
	}

	.cover-picker__grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 9rem), 1fr));
		gap: 0.75rem;
		margin: 1rem 0;
	}

	.cover-picker__option {
		display: grid;
		align-content: start;
		gap: 0.4rem;
		min-width: 0;
		padding: 0.5rem;
		border: 2px solid var(--pixel-divider);
		border-radius: 0.4rem;
		background: transparent;
		color: var(--pixel-text);
		font: inherit;
		text-align: left;
		cursor: pointer;
	}

	.cover-picker__option:hover {
		border-color: var(--pixel-border-strong);
	}

	.cover-picker__option:focus-visible {
		outline: 2px solid var(--pixel-focus);
		outline-offset: 2px;
	}

	.cover-picker__option[aria-checked='true'] {
		border-color: var(--pixel-accent);
		background: var(--pixel-surface);
	}

	.cover-picker__image {
		position: relative;
		display: grid;
		place-items: center;
		aspect-ratio: 3 / 4;
		overflow: hidden;
		border-radius: 0.25rem;
		background: var(--pixel-field);
	}

	.cover-picker__image img {
		display: block;
		max-width: 100%;
		max-height: 100%;
		object-fit: contain;
	}

	.cover-picker__current {
		position: absolute;
		top: 0.35rem;
		left: 0.35rem;
		padding: 0.25rem 0.4rem;
		border-radius: 0.25rem;
		background: var(--pixel-accent);
		color: var(--pixel-on-accent);
		font-size: 0.45rem;
		text-transform: uppercase;
	}

	.cover-picker__label {
		font-size: 0.5rem;
		line-height: 1.5;
		overflow-wrap: anywhere;
	}

	.cover-picker__size {
		font-size: 0.45rem;
		color: var(--pixel-muted);
	}
</style>
