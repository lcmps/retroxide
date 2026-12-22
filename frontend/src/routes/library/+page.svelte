<script lang="ts">
	import Select from '#lib/components/ui/Select.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { Tooltip } from 'bits-ui';
	import LibrarySort from '#lib/components/LibrarySort.svelte';
	import BiosPanel from '#lib/components/rom/BiosPanel.svelte';
	import { startsOpen } from '#lib/bios/panel.js';
	import LoadMoreSentinel from '#lib/components/LoadMoreSentinel.svelte';
	import RomCover from '#lib/components/RomCover.svelte';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { platformBadge } from '#lib/platforms/badges.js';
	import { platforms } from '#lib/platforms/catalog.svelte.js';
	import { RomPager } from '#lib/roms/pager.svelte.js';
	import { applySortToParams, sortFromParams, type RomSort } from '#lib/roms/sort.js';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import BulkConfirm from '#lib/components/library/BulkConfirm.svelte';
	import SelectionBar, { type SelectionBarAction } from '#lib/components/library/SelectionBar.svelte';
	import { LibrarySelection } from '#lib/library/selection.svelte.js';
	import type { BulkResult, Library } from '#lib/api/types.js';
	import { listLibraries } from '#lib/api/client.js';
	import { logger } from '#lib/utils/logger.js';
	import { coverMark, filterLabel, isVerificationFilter, VERIFICATION_FILTERS } from '#lib/dat/labels.js';
	import { display } from '#lib/display.svelte.js';
	import { topics, watch } from '#lib/live/live.js';
	import { onMount, untrack } from 'svelte';

	/** Wait for typing to pause before searching the server. */
	const SEARCH_DEBOUNCE_MS = 250;
	/** A batch of uploads finishes many jobs: the grid is read again at most this often. */
	const LIBRARY_GAP_MS = 3_000;

	const pager = new RomPager();
	let ready = $state(false);
	let initErrorMessage = $state('');
	let loadedOnce = false;

	const t = useTranslate(i18n);

	const selectedPlatform = $derived(page.url.searchParams.get('platform')?.trim() ?? '');
	const searchQuery = $derived(page.url.searchParams.get('q')?.trim().toLowerCase() ?? '');
	const sort = $derived(sortFromParams(page.url.searchParams));
	/** A shelf's ID: the page then shows only the ROMs on it. Older links name it library=. */
	const libraryId = $derived((page.url.searchParams.get('shelf') ?? page.url.searchParams.get('library'))?.trim() ?? '');
	let libraries = $state<Library[]>([]);
	const currentLibrary = $derived(libraryId ? (libraries.find((library) => library.library_id === libraryId) ?? null) : null);
	/** Keeps ROMs by their check against the DAT; see VERIFICATION_FILTERS. */
	const verification = $derived.by(() => {
		const value = page.url.searchParams.get('verification');
		return isVerificationFilter(value) ? value : undefined;
	});
	const pageTitle = $derived.by(() => {
		const platformName = selectedPlatform ? platforms.nameFor(selectedPlatform) : '';
		if (libraryId) {
			const name = currentLibrary?.name ?? t('library.title', 'Library');
			return platformName ? `${name} · ${platformName}` : name;
		}
		return platformName || t('library.title', 'Library');
	});
	const filtered = $derived(Boolean(selectedPlatform || searchQuery || verification));
	/** The library (or the library being viewed) without search or platform, in the same order. */
	const clearFiltersHref = $derived.by(() => {
		const params = applySortToParams(new URLSearchParams(), sort);
		if (libraryId) params.set('shelf', libraryId);
		return params.size > 0 ? `/library?${params}` : '/library';
	});
	/** What the grid lists, as the server filters it. */
	const listFilters = $derived({
		platform: selectedPlatform || undefined,
		q: searchQuery || undefined,
		sort: sort?.field,
		order: sort?.order,
		verification,
		library: libraryId || undefined
	});
	const countLabel = $derived.by(() => {
		const count = pager.total;
		if (count === null) return '';
		if (searchQuery) {
			return count === 1 ? t('library.results.one', '1 result') : t('library.results.other', '{count} results', { count });
		}
		return count === 1 ? t('library.count.one', '1 ROM') : t('library.count.other', '{count} ROMs', { count });
	});
	const loadErrorMessage = $derived(
		initErrorMessage || (pager.error ? getErrorMessage(pager.error, 'library.roms.error', 'Failed to load ROMs', t) : '')
	);

	// Filtering and search run on the server, one page at a time, so large catalogs load only
	// what is on screen. Filter changes restart from the first page.
	$effect(() => {
		const filters = listFilters;
		if (!ready) {
			return;
		}
		const timer = setTimeout(() => void pager.reset(filters), loadedOnce ? SEARCH_DEBOUNCE_MS : 0);
		loadedOnce = true;
		return () => clearTimeout(timer);
	});

	// ROMs added from uploads, or given their metadata, show up without reloading the page.
	$effect(() => {
		if (!ready) return;
		return watch([topics.roms], () => void pager.refresh(), { gapMs: LIBRARY_GAP_MS });
	});


	/** Keeps the order in the URL, beside the search and platform, so it survives reloads and links. */
	const selection = new LibrarySelection();
	let confirmAction = $state<SelectionBarAction>('download');
	let confirmOpen = $state(false);
	const selectedCount = $derived(selection.count(pager.total));
	const romSelection = $derived(selection.toSelection({ search: searchQuery, platform: selectedPlatform, library: libraryId }));
	const order = $derived(pager.items.map((rom) => rom.rom_id));

	// A selection belongs to the search it was made in; another search starts afresh.
	$effect(() => {
		void searchQuery;
		void selectedPlatform;
		void verification;
		void libraryId;
		untrack(() => selection.clear());
	});

	function pick(event: MouseEvent, index: number): void {
		selection.toggle(order, index, event.shiftKey);
	}

	function openConfirm(action: SelectionBarAction): void {
		confirmAction = action;
		confirmOpen = true;
	}

	/**
	 * Deleted ROMs, and ROMs taken out of the library being viewed, leave the grid; with everything
	 * matching selected, the server chose them.
	 */
	function finished(action: SelectionBarAction, result: BulkResult): void {
		if (result.done === 0) return;
		if (action === 'library_add' || action === 'library_remove') void loadLibraries();
		// Renamed ROMs are read again, in their new order.
		if (action === 'dat_name') {
			void pager.reset(listFilters);
			selection.clear();
			return;
		}
		if (action !== 'delete' && action !== 'library_remove') return;
		if (selection.allMatching) {
			void pager.reset(listFilters);
		} else {
			const skipped = new Set(result.skipped.map((item) => item.id));
			pager.remove([...selection.ids].filter((id) => !skipped.has(id)));
		}
		selection.clear();
	}

	function leaveOnEscape(event: KeyboardEvent): void {
		if (event.key === 'Escape' && selection.active && !confirmOpen) selection.exit();
	}

	function changeVerification(value: string): void {
		const params = new URLSearchParams(page.url.searchParams.toString());
		if (isVerificationFilter(value)) params.set('verification', value);
		else params.delete('verification');
		void goto(params.size > 0 ? `/library?${params.toString()}` : '/library', { replace: true, reset: false });
	}

	function changeSort(next: RomSort): void {
		const params = applySortToParams(page.url.searchParams, next);
		void goto(params.size > 0 ? `/library?${params.toString()}` : '/library', {
			replace: true,
			reset: false
		});
	}

	/** The libraries, for the page's title and for adding ROMs to; the grid works without them. */
	async function loadLibraries(): Promise<void> {
		try {
			libraries = await listLibraries();
		} catch (error) {
			logger.warn('Unable to load the libraries.', error);
		}
	}

	onMount(() => {
		void loadLibraries();
		void i18n
			.initialize()
			.catch((error: unknown) => {
				initErrorMessage = getErrorMessage(error, 'library.roms.error', 'Failed to load ROMs', t);
			})
			.finally(() => {
				ready = true;
			});
	});
</script>

<svelte:head>
	<title>{pageTitle} · Retroxide</title>
</svelte:head>

<svelte:window onkeydown={leaveOnEscape} />

<section class="page-shell stack" aria-labelledby="library-title" style="--layout-gap: 2.75rem">
	<div class="library-heading">
		<div class="library-heading__title">
			{#if libraryId}<a class="library-back" href={resolve('/shelves')}>{t('library.backToShelves', '← Shelves')}</a>{/if}
			<h1 id="library-title" class="page-title">{pageTitle}</h1>
			{#if countLabel && pager.items.length > 0}<p class="library-count" aria-live="polite">{countLabel}</p>{/if}
		</div>
		<div class="library-heading__tools">
			<!-- Acting on many ROMs follows the search and platform only, so not while filtering on verification. -->
			{#if !selection.active && pager.items.length > 0 && !verification}
				<ActionButton type="button" variant="secondary" onclick={() => selection.enter()}>{t('library.bulk.select', 'Select')}</ActionButton>
			{/if}
			<label class="library-filter">
				<span class="visually-hidden">{t('library.verification.label', 'Verification')}</span>
				<Select
					class={verification ? 'library-filter__select active' : 'library-filter__select'}
					value={verification ?? ''}
					onchange={changeVerification}
					items={[{ value: '', label: t('library.verification.any', 'Any verification') }, ...VERIFICATION_FILTERS.map((filter) => ({ value: filter, label: filterLabel(filter, t) }))]}
				/>
			</label>
			<LibrarySort {sort} onchange={changeSort} />
		</div>
	</div>

	{#if selectedPlatform}
		<BiosPanel platform={selectedPlatform} initiallyOpen={startsOpen(page.url.searchParams)} />
	{/if}

	{#if pager.items.length === 0 && (pager.loading || !ready)}
		<p class="library-state" role="status">{t('library.roms.loading', 'Loading ROMs...')}</p>
	{:else if pager.items.length === 0 && !pager.error}
		<p class="library-state" role="status">
			{#if libraryId && !filtered}
				{t('library.roms.emptyShelf', 'Nothing on this shelf yet. Select ROMs in your library and choose Add to shelf.')}
				<a href={resolve('/library')}>{t('library.roms.openLibrary', 'Open the library')}</a>
			{:else if filtered}
				{t('library.roms.empty', 'No ROMs matched the current filters.')}
				<a href={clearFiltersHref}>{t('library.roms.clearFilters', 'Clear filters')}</a>
			{:else}
				{t('library.roms.emptyLibrary', 'Your library is empty.')}
				<a href={resolve('/uploads')}>{t('library.roms.uploadFirst', 'Upload ROMs')}</a>
			{/if}
		</p>
	{:else}
		<ul class="rom-gallery" aria-label={t('library.roms.title', 'ROM Catalog')} aria-busy={pager.loading}>
			{#each pager.items as rom, index (rom.rom_id)}
				{const badge = $derived(platformBadge(rom.platform))}
				{const discs = $derived(rom.disc_count > 1 ? t('library.discCount', '{count} discs', { count: rom.disc_count }) : '')}
				{const mark = $derived(display.coverBadges ? coverMark(rom.verification, t) : null)}
				{const label = $derived([rom.title, rom.platform_name, discs, mark?.label].filter(Boolean).join(", "))}
				{#snippet face()}
					<div class="rom-cover" aria-hidden="true">
						<RomCover romId={rom.rom_id} coverArtUrl={rom.cover_art_url} coverThumbUrl={rom.cover_thumb_url} />
						{#if badge}<div class="rom-platform">{badge}</div>{/if}
						{#if discs}<div class="rom-discs">{discs}</div>{/if}
						{#if mark && !selection.active}<div class="rom-check-mark rom-check-mark--{mark.tone}">{mark.icon}</div>{/if}
						{#if selection.active}<div class={['rom-check', { 'rom-check--on': selection.has(rom.rom_id) }]}></div>{/if}
					</div>
					<Tooltip.Root>
						<Tooltip.Trigger>
							{#snippet child({ props })}
								<span {...props}>{rom.title}</span>
							{/snippet}
						</Tooltip.Trigger>
						<Tooltip.Portal>
							<Tooltip.Content class="rom-tooltip" sideOffset={6}>
								<p class="rom-tooltip__title">{rom.title}</p>
								<p class="rom-tooltip__platform">{rom.platform_name}</p>
								{#if discs}<p class="rom-tooltip__platform">{discs}</p>{/if}
							</Tooltip.Content>
						</Tooltip.Portal>
					</Tooltip.Root>
				{/snippet}
				<li>
					{#if selection.active}
						<!-- In selection mode a cover is picked, not opened; shift picks a range. -->
						<button type="button" class="rom-tile rom-tile--pick" aria-label={label} aria-pressed={selection.has(rom.rom_id)} onclick={(event) => pick(event, index)}>
							{@render face()}
						</button>
					{:else}
						<!-- The cover is hidden from screen readers, so the link names the platform the badge shows. -->
						<a class="rom-tile" href={resolve("/rom/[rom_id]", { rom_id: rom.rom_id })} aria-label={label}>
							{@render face()}
						</a>
					{/if}
				</li>
			{/each}
		</ul>
		{#if !pager.exhausted && !pager.error}
			<LoadMoreSentinel onvisible={() => void pager.loadMore()} key={pager.items.length} />
		{/if}
	{/if}

	{#if selection.active}
		<SelectionBar
			count={selectedCount}
			total={pager.total}
			allMatching={selection.allMatching}
			busy={confirmOpen}
			inLibrary={Boolean(currentLibrary)}
			onselectall={() => selection.selectAllMatching()}
			onclear={() => selection.clear()}
			ondone={() => selection.exit()}
			onaction={openConfirm}
		/>
		<BulkConfirm bind:open={confirmOpen} action={confirmAction} count={selectedCount} selection={romSelection} {libraries} {currentLibrary} onfinished={finished} />
	{/if}

  {#if loadErrorMessage}
    <p class="message message--error" role="alert">{loadErrorMessage}</p>
  {/if}
</section>

<style>
	h1 {
		line-height: 1.35;
	}

	.library-back {
		font-size: 0.6rem;
		color: var(--pixel-muted);
	}

	/* The title and the sort buttons share a row, the buttons at its end; narrow screens wrap them. */
	.library-heading {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.75rem 1.5rem;
	}

	.library-heading__tools {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.75rem;
	}

	.library-heading__title {
		display: grid;
		gap: 0.4rem;
	}

	/* Drawn like the sort buttons beside it. */
	.library-filter :global(.library-filter__select) {
		min-height: 2.25rem;
		padding: 0.35rem 0.5rem;
		border: 2px solid var(--pixel-border);
		border-radius: 0.4rem;
		background: transparent;
		color: var(--pixel-muted);
		font-size: 0.55rem;
		cursor: pointer;
	}

	.library-filter :global(.library-filter__select:hover),
	.library-filter :global(.library-filter__select.active) {
		border-color: var(--pixel-border-strong);
		color: var(--pixel-text);
	}

	.library-filter :global(.library-filter__select.active) {
		background: var(--pixel-panel-strong);
	}

	.visually-hidden {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
	}

	.library-count {
		margin: 0;
		color: var(--pixel-muted);
		font-size: 0.55rem;
	}

	.library-state a {
		margin-inline-start: 0.4rem;
		color: var(--pixel-text);
	}

	.library-state {
		margin: -1.75rem 0 0;
		font-size: 0.6rem;
		color: var(--pixel-muted);
	}

	.rom-gallery {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(7.75rem, 1fr));
		gap: 1.5rem;
		margin: -1.25rem 0 0;
		padding: 0;
		list-style: none;
		justify-items: start;
	}

	/* Tiles far off screen are not laid out or painted until they scroll near, so a long
	   library costs little more to keep than a short one. The intrinsic size keeps the
	   scrollbar honest for tiles that have not been laid out yet. */
	.rom-gallery > li {
		content-visibility: auto;
		contain-intrinsic-size: auto 7.75rem auto 13.5rem;
	}

	.rom-tile {
		display: grid;
		gap: 0.55rem;
		width: 7.75rem;
		color: var(--pixel-text);
		font-size: 0.5rem;
		line-height: 1.5;
	}

	.rom-cover {
		position: relative;
		width: 7.75rem;
		aspect-ratio: 25 / 36;
		background: var(--pixel-field);
		border-radius: 0.5rem;
		overflow: hidden;
	}

	/* A floating plate; four hard shadows draw its border, leaving the corners cut like a pixel font's. */
	.rom-platform {
		position: absolute;
		left: 50%;
		bottom: 0.5625rem;
		transform: translateX(-50%);
		min-width: 2.875rem;
		padding: 0.3125rem 0.4375rem 0.25rem;
		background: var(--pixel-bg);
		box-shadow:
			0 -2px 0 var(--pixel-accent-strong),
			0 2px 0 var(--pixel-accent-strong),
			-2px 0 0 var(--pixel-accent-strong),
			2px 0 0 var(--pixel-accent-strong);
		color: var(--pixel-text);
		font-size: 0.5rem;
		line-height: 1;
		text-align: center;
		white-space: nowrap;
	}

	/* Same plate as the platform's, at the top right so the two never meet. */
	.rom-discs {
		position: absolute;
		top: 0.5625rem;
		right: 0.5625rem;
		max-width: calc(100% - 1.125rem);
		padding: 0.3125rem 0.4375rem 0.25rem;
		background: var(--pixel-bg);
		box-shadow:
			0 -2px 0 var(--pixel-accent-strong),
			0 2px 0 var(--pixel-accent-strong),
			-2px 0 0 var(--pixel-accent-strong),
			2px 0 0 var(--pixel-accent-strong);
		color: var(--pixel-text);
		font-size: 0.5rem;
		line-height: 1;
		white-space: nowrap;
	}

	/* Same plate as the others, in the top-left corner the selection box takes while selecting. */
	.rom-check-mark {
		position: absolute;
		top: 0.5625rem;
		left: 0.5625rem;
		min-width: 1.25rem;
		padding: 0.3125rem 0.375rem 0.25rem;
		background: var(--pixel-bg);
		box-shadow:
			0 -2px 0 currentColor,
			0 2px 0 currentColor,
			-2px 0 0 currentColor,
			2px 0 0 currentColor;
		font-size: 0.55rem;
		font-weight: bold;
		line-height: 1;
		text-align: center;
	}

	.rom-check-mark--good {
		color: var(--pixel-accent-strong);
	}

	.rom-check-mark--warning {
		color: var(--pixel-danger-text);
	}

	.rom-check-mark--muted {
		color: var(--pixel-muted);
	}

	.rom-tile:hover .rom-cover,
	.rom-tile:focus-visible .rom-cover {
		outline: 2px solid var(--pixel-focus);
		outline-offset: 3px;
	}

	.rom-tile--pick {
		padding: 0;
		border: 0;
		background: none;
		font: inherit;
		font-size: 0.5rem;
		text-align: left;
		cursor: pointer;
	}

	/* Drawn inside the cover: the tiles' content-visibility clips anything outside them. */
	.rom-tile--pick[aria-pressed='true'] .rom-cover::after {
		content: '';
		position: absolute;
		inset: 0;
		border: 3px solid var(--pixel-focus);
		border-radius: inherit;
		pointer-events: none;
	}

	/* A box in the cover's top-left corner (the disc count has the right), ticked when picked. */
	.rom-check {
		position: absolute;
		top: 0.4rem;
		left: 0.4rem;
		width: 1.1rem;
		height: 1.1rem;
		border: 2px solid var(--pixel-text);
		border-radius: 0.2rem;
		background: rgb(0 0 0 / 55%);
	}

	.rom-check--on {
		border-color: var(--pixel-focus);
		background: var(--pixel-focus);
	}

	.rom-check--on::after {
		content: '';
		position: absolute;
		left: 0.28rem;
		top: 0.05rem;
		width: 0.3rem;
		height: 0.6rem;
		border: solid var(--pixel-bg, #000);
		border-width: 0 2px 2px 0;
		transform: rotate(45deg);
	}

	.rom-tile span {
		display: block;
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
	}

	:global(.rom-tooltip) {
		z-index: 30;
		max-width: 16rem;
		padding: 0.6rem 0.75rem;
		background: var(--pixel-window, var(--pixel-panel-strong));
		border: 2px solid var(--pixel-window-border, var(--pixel-border-strong));
		box-shadow: var(--pixel-window-frame, var(--pixel-shadow, 4px 4px 0 rgba(0, 0, 0, 0.4)));
	}

	:global(.rom-tooltip__title) {
		margin: 0;
		font-size: 0.55rem;
		line-height: 1.5;
		color: var(--pixel-text);
		word-break: break-word;
	}

	:global(.rom-tooltip__platform) {
		margin: 0.4rem 0 0;
		font-size: 0.5rem;
		color: var(--pixel-muted);
	}

	.message {
		margin: 0;
		font-size: 0.55rem;
		color: var(--pixel-danger-text);
	}

	@media (max-width: 640px) {
		.library-heading {
			justify-content: center;
			text-align: center;
		}

		.library-state {
			text-align: center;
		}
		/* Fixed-width columns centred as a group, instead of stretched tracks hugging the left. */
		.rom-gallery { grid-template-columns: repeat(auto-fill, 6.25rem); justify-content: center; gap: 1.25rem 1rem; }
		.rom-tile, .rom-cover { width: 6.25rem; }
		.rom-gallery > li { contain-intrinsic-size: auto 6.25rem auto 11rem; }
	}
</style>
