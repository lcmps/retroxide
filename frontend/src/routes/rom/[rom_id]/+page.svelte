<script lang="ts">
  import Select from '#lib/components/ui/Select.svelte';
  import { goto } from '$app/navigation';
  import type { PageProps } from './$types';
  import { resolve } from '$app/paths';
  import ActionButton from '#lib/components/ActionButton.svelte';
  import ConfirmDialog from '#lib/components/ui/ConfirmDialog.svelte';
  import Hint from '#lib/components/ui/Hint.svelte';
  import ShareButton from '#lib/components/rom/ShareButton.svelte';
  import RomEditForm from '#lib/components/rom/RomEditForm.svelte';
  import { platforms } from '#lib/platforms/catalog.svelte.js';
  import { tick, untrack } from 'svelte';
  import { deleteRom, downloadRom, getRom, requestChdRepair, requestCompression, scrapeRom, uploadRomCover } from '#lib/api/client.js';
  import { i18n } from '#lib/i18n/store.svelte.js';
  import CompressionProgress from '#lib/components/rom/CompressionProgress.svelte';
  import DiscTracks from '#lib/components/rom/DiscTracks.svelte';
  import RomFiles from '#lib/components/rom/RomFiles.svelte';
  import RomMedia from '#lib/components/rom/RomMedia.svelte';
  import SignedImage from '#lib/components/SignedImage.svelte';
  import DiscSwitcher from '#lib/components/rom/DiscSwitcher.svelte';
  import DiscManager from '#lib/components/rom/DiscManager.svelte';
  import { compressionOutcome, pickDisc, rememberRequested } from '#lib/rom/discs.js';
  import { topics, watch } from '#lib/live/live.js';
  import type { DownloadFormat, DownloadOption, RomDiscEntry } from '#lib/api/types.js';
  import { ApiClientError } from '#lib/api/errors.js';
  import { getErrorMessage, getValidationAwareErrorMessage } from '#lib/helpers/error.js';
  import { useTranslate } from '#lib/i18n/helpers.js';
  import type { RomDetail } from '#lib/api/types.js';
  import VerificationBadge from '#lib/components/dat/VerificationBadge.svelte';
  import { plainTitle } from '#lib/dat/labels.js';
  import Markdown from '#lib/components/ui/Markdown.svelte';
  import CoverPicker from '#lib/components/rom/CoverPicker.svelte';

  let { data }: PageProps = $props();

  let rom = $state<RomDetail | null>(null);
  let loading = $state(false);
  let downloading = $state(false);
  let scraping = $state(false);
  let deleting = $state(false);
  /** True while a disc change runs; it holds Scrape, Delete, Save and the cover upload. */
  let discBusy = $state(false);
  let deleteOpen = $state(false);
  let editing = $state(false);
  /** The title the editor starts from when opened by "Use the DAT name". */
  let editTitle = $state<string | undefined>();
  let editButton = $state<HTMLElement | null>(null);
  let message = $state('');
  let coverInput = $state<HTMLInputElement>();
  let uploadingCover = $state(false);
  let coverMessage = $state('');
  let coverFailed = $state(false);

  /** What the server accepts as a cover. */
  const COVER_TYPES = ['image/png', 'image/jpeg', 'image/webp'];
  const MAX_COVER_BYTES = 5 * 1024 * 1024;

  const t = useTranslate(i18n);

  const dateFormat = $derived(new Intl.DateTimeFormat(i18n.locale, { dateStyle: 'long' }));

  /** Names what identified a ROM; unknown sources are shown as they are. */
  function identifiedBy(source: string): string {
    switch (source) {
      case 'hasheous': return 'Hasheous';
      case 'libretro': return t('rom.identifiedBy.libretro', 'libretro database');
      case 'dat': return t('rom.identifiedBy.dat', 'DAT file');
      case 'manual': return t('rom.identifiedBy.manual', 'Edited by hand');
      case 'retroxide_filename_v1': return t('rom.identifiedBy.filename', 'File name');
      default: return source;
    }
  }

  /** Names the sites a ROM's links point to. */
  const linkNames: Record<string, string> = {
    igdb: 'IGDB',
    mobygames: 'MobyGames',
    wikipedia: 'Wikipedia',
    retroachievements: 'RetroAchievements',
    thegamesdb: 'TheGamesDB',
    screenscraper: 'ScreenScraper',
    launchbox: 'LaunchBox',
    giantbomb: 'Giant Bomb'
  };

  function linkName(source: string): string {
    return source === 'manual' ? t('rom.links.manual', 'Manual') : (linkNames[source] ?? source);
  }

  /** Metadata shown in the details box; empty values are omitted. */
  const fields = $derived(
    rom
      ? [
          { key: 'rom.fields.platform', label: 'Platform', value: rom.platform_name || rom.platform },
          { key: 'rom.fields.region', label: 'Region', value: rom.region },
          { key: 'rom.fields.version', label: 'Version', value: rom.version },
          { key: 'rom.fields.publisher', label: 'Publisher', value: rom.publisher },
          { key: 'rom.fields.release_year', label: 'Release year', value: rom.release_year },
          { key: 'rom.fields.genre', label: 'Genre', value: rom.genre },
          { key: 'rom.fields.languages', label: 'Languages', value: rom.languages?.join(', ') },
          { key: 'rom.fields.identified_by', label: 'Identified by', value: identifiedBy(rom.identified_by) },
          { key: 'rom.fields.added_at', label: 'Added', value: rom.added_at ? dateFormat.format(new Date(rom.added_at)) : '' },
          { key: 'rom.fields.uploader', label: 'Added by', value: rom.uploader?.name }
        ].filter((field): field is { key: string; label: string; value: string } => Boolean(field.value?.trim()))
      : []
  );

  async function loadRom(romId: string) {
    loading = true;
    message = '';

    try {
      const loaded = await getRom(romId);
      if (romId !== data.romId) return;
      rom = loaded;
    } catch (error) {
      if (romId !== data.romId) return;
      message = getErrorMessage(error, 'rom.messages.loadFailure', 'Failed to load ROM', t);
      rom = null;
    } finally {
      if (romId === data.romId) loading = false;
    }
  }

  // The cover URL is signed, so the browser loads it directly; a new upload gives a new URL.
  const coverUrl = $derived(rom?.cover_art_url ?? null);

  /** Uploads the chosen image straight away; it does not wait for the details form to be saved. */
  async function changeCover(event: Event & { currentTarget: HTMLInputElement }): Promise<void> {
    const file = event.currentTarget.files?.[0];
    // Cleared so that choosing the same file again, say after a failure, still fires a change.
    event.currentTarget.value = '';
    if (!rom || !file) return;
    const romId = rom.rom_id;
    coverFailed = true;
    if (!COVER_TYPES.includes(file.type)) {
      coverMessage = t('rom.cover.unsupported', 'The cover must be a PNG, JPEG, or WebP image.');
      return;
    }
    if (file.size > MAX_COVER_BYTES) {
      coverMessage = t('rom.cover.tooLarge', 'The cover must be 5 MiB or smaller.');
      return;
    }
    coverFailed = false;
    coverMessage = '';
    uploadingCover = true;
    try {
      const updated = await uploadRomCover(romId, file);
      if (romId !== data.romId) return;
      rom = updated;
      coverMessage = t('rom.cover.saved', 'Cover art updated.');
    } catch (error) {
      if (romId !== data.romId) return;
      coverFailed = true;
      coverMessage = getValidationAwareErrorMessage(error, 'rom.cover.error', 'Failed to upload the cover art', t);
    } finally {
      if (romId === data.romId) uploadingCover = false;
    }
  }

  /** The discs as a list; an old response without them gets the one disc the ROM itself shows. */
  function discEntries(detail: RomDetail | null): RomDiscEntry[] {
    if (!detail) return [];
    if (detail.discs?.length) return detail.discs;
    return detail.disc ? [{ number: 1, rom_file_id: '', filename: '', size: 0, hash: detail.hash, disc: detail.disc }] : [];
  }

  let selectedDisc = $state<number | null>(null);
  const discs = $derived(discEntries(rom));
  const multiDisc = $derived((rom?.discs?.length ?? 0) > 1);
  const current = $derived(pickDisc(rom?.discs ?? [], selectedDisc));
  /** The disc the page shows and acts on; a single disc is just the ROM's own, as before. */
  const currentDisc = $derived(multiDisc ? (current?.disc ?? null) : (rom?.disc ?? null));
  const currentDownloads = $derived(multiDisc ? current?.downloads : rom?.downloads);
  /** Sent only with several discs, so a single disc makes the requests it always did. */
  const discParam = $derived(multiDisc ? current?.number : undefined);
  const anyRequested = $derived(discs.some((entry) => entry.disc?.compression_requested));

  /** The formats this ROM downloads in, the one it was uploaded in first. */
  const downloads = $derived<DownloadOption[]>(currentDownloads?.length ? currentDownloads : [{ format: 'file', extension: '' }]);
  let downloadFormat = $state<DownloadFormat>('file');
  let compressing = $state(false);
  /** Every disc seen waiting this round, kept until the round's result is shown. */
  let roundRequested: string[] = [];
  /** While the server cannot say how a disc's work moves along, the ROM is read again this often. */
  const DISC_REFRESH_MS = 2_000;
  /** Compression reports every percent, and a batch of checks many files: the ROM is read again at most this often. */
  const DISC_GAP_MS = 500;

  // Start on the first format whenever the ROM, and so its formats, change.
  $effect(() => {
    if (!downloads.some((option) => option.format === downloadFormat)) downloadFormat = downloads[0].format;
  });

  function formatLabel(option: DownloadOption): string {
    switch (option.format) {
      case 'chd':
        return t('rom.download.chd', 'CHD (.chd)');
      case 'iso':
        return t('rom.download.iso', 'ISO (.iso)');
      case 'tracks':
        return option.sheet === 'gdi' ? t('rom.download.gdi', 'GDI and tracks (.zip)') : t('rom.download.cue', 'CUE/BIN (.zip)');
      default:
        return t('rom.download.file', 'Original ({extension})', { extension: option.extension });
    }
  }

  async function compressCurrentRom(): Promise<void> {
    if (!rom) return;
    const romId = rom.rom_id;
    compressing = true;
    message = '';
    try {
      const updated = await requestCompression(romId, discParam);
      if (romId !== data.romId) return;
      rom = updated;
      message = t('rom.messages.compressQueued', 'Compressing to CHD in the background.');
    } catch (error) {
      if (romId !== data.romId) return;
      message = getErrorMessage(error, 'rom.errors.compress', 'Failed to start compressing the disc', t);
    } finally {
      if (romId === data.romId) compressing = false;
    }
  }

  const repairing = $derived(discs.filter((entry) => entry.chd_check === 'repairing').map((entry) => entry.rom_file_id));
  let repairRequesting = $state(false);

  async function repairDisc(file: RomDiscEntry): Promise<void> {
    if (!rom) return;
    const romId = rom.rom_id;
    repairRequesting = true;
    message = '';
    try {
      const updated = await requestChdRepair(romId, multiDisc ? file.number : undefined);
      if (romId !== data.romId) return;
      rom = updated;
    } catch (error) {
      if (romId !== data.romId) return;
      message = getErrorMessage(error, 'rom.errors.repair', 'Failed to start correcting the CHD', t);
    } finally {
      if (romId === data.romId) repairRequesting = false;
    }
  }

  /**
   * Reads the ROM again when the server says it or one of its files changed: its metadata
   * arrived, a file was checked, or a compression or CHD correction moved along. Says how the
   * discs' work ended once it has.
   */
  async function refreshRom(): Promise<void> {
    if (!rom) return;
    const romId = rom.rom_id;
    roundRequested = rememberRequested(roundRequested, discs);
    const waitingRepair = repairing;
    try {
      const updated = await getRom(romId);
      if (rom?.rom_id !== romId) return;
      const entries = discEntries(updated);
      rom = updated;
      if (roundRequested.length) {
        const outcome = compressionOutcome(roundRequested, entries);
        if (outcome !== 'running') {
          roundRequested = [];
          message = outcome === 'compressed'
            ? t('rom.messages.compressed', 'Compressed to CHD.')
            : t('rom.messages.compressFailed', 'The disc could not be compressed; it is kept as it was.');
        }
      }
      const repaired = entries.filter((entry) => waitingRepair.includes(entry.rom_file_id) && entry.chd_check !== 'repairing');
      if (repaired.length) {
        message = repaired.every((entry) => entry.chd_check === 'ok')
          ? t('rom.messages.repaired', 'The hash stored in the CHD was corrected.')
          : t('rom.messages.repairFailed', 'The CHD could not be corrected; it is kept as it was. The jobs page says why.');
      }
    } catch {
      // Tried again on the next change.
    }
  }

  const watched = $derived(rom ? [topics.rom(rom.rom_id), ...discs.map((entry) => topics.file(entry.rom_file_id))].join(',') : '');
  /** Whether a disc is being compressed or corrected: then, with the server unreachable, the page asks on its own. */
  const discWorking = $derived(anyRequested || repairing.length > 0);
  $effect(() => {
    if (!watched) return;
    return watch(watched.split(','), () => void refreshRom(), { fallbackMs: discWorking ? DISC_REFRESH_MS : undefined, gapMs: DISC_GAP_MS });
  });

  async function downloadCurrentRom(format?: DownloadFormat, disc?: number): Promise<void> {
    if (!rom) {
      return;
    }

    downloading = true;
    message = '';
    try {
      // The browser streams the file to disk through a signed link.
      await downloadRom(rom.rom_id, format, disc);
    } catch (error) {
      message = getErrorMessage(error, 'common.errors.download', 'Failed to download ROM', t);
    } finally {
      downloading = false;
    }
  }

  /** The cover picker is open; quietly when a metadata fetch opened it. */
  let coverPickerOpen = $state(false);
  let coverPickerQuiet = $state(false);

  function openCoverPicker(quiet: boolean): void {
    coverPickerQuiet = quiet;
    coverPickerOpen = true;
  }

  async function scrapeCurrentRom(): Promise<void> {
    if (!rom) {
      return;
    }

    const romId = rom.rom_id;
    scraping = true;
    message = '';
    try {
      const updated = await scrapeRom(romId);
      if (romId !== data.romId) return;
      rom = updated;
      message = t('rom.messages.scrapeSuccess', 'Scrape complete.');
      // Offer the other covers the databases have; with no choice to make, it stays closed.
      openCoverPicker(true);
    } catch (error) {
      if (romId !== data.romId) return;
      if (error instanceof ApiClientError && error.code === 'not_found') {
        message = t('rom.messages.scrapeNoMatch', 'No match found for this ROM.');
      } else if (error instanceof ApiClientError && error.code === 'upstream_unavailable') {
        message = t('rom.messages.scrapeUnavailable', 'Metadata services are unavailable. Try again later.');
      } else {
        message = getErrorMessage(error, 'rom.messages.scrapeFailure', 'Scrape failed.', t);
      }
      // The ROM was checked against its DAT before the metadata lookup failed, which may have
      // renamed or moved it: show it as it is now.
      try {
        const current = await getRom(romId);
        if (romId === data.romId) rom = current;
      } catch {
        // The page keeps the ROM as it was loaded.
      }
    } finally {
      if (romId === data.romId) scraping = false;
    }
  }

  async function closeEditor(): Promise<void> {
    editing = false;
    editTitle = undefined;
    coverMessage = '';
    // Return focus to where editing started, for keyboard and screen-reader users.
    await tick();
    editButton?.focus();
  }

  async function saveEdits(updated: RomDetail): Promise<void> {
    if (updated.rom_id !== data.romId) return;
    rom = updated;
    message = t('rom.edit.saved', 'Changes saved.');
    // The platform may have changed, which changes the platform filter's options.
    void platforms.refresh();
    await closeEditor();
  }

  async function deleteCurrentRom(): Promise<void> {
    if (!rom || deleting) return;
    const romId = rom.rom_id;
    deleting = true;
    message = '';
    try {
      await deleteRom(romId);
      deleteOpen = false;
      await goto(resolve('/library'));
    } catch (error) {
      if (romId !== data.romId) return;
      deleteOpen = false;
      message = getErrorMessage(error, 'rom.messages.deleteFailure', 'Failed to delete ROM', t);
    } finally {
      if (romId === data.romId) deleting = false;
    }
  }

  /** After a reorder or remove the numbers change, so the same disc is found again by its file. */
  function discsChanged(updated: RomDetail): void {
    if (updated.rom_id !== data.romId) return;
    const file = current?.rom_file_id;
    const same = updated.discs?.find((entry) => entry.rom_file_id === file);
    selectedDisc = same?.number ?? null;
    rom = updated;
  }

  // SvelteKit reuses this page between /rom/[rom_id] URLs, so a new ID, such as after a split or
  // the Back button, starts over: it clears everything that belonged to the previous ROM.
  $effect(() => {
    const romId = data.romId;
    untrack(() => {
      rom = null;
      selectedDisc = null;
      editing = false;
      deleteOpen = false;
      compressing = false;
      repairRequesting = false;
      scraping = false;
      deleting = false;
      uploadingCover = false;
      discBusy = false;
      roundRequested = [];
      coverMessage = '';
      coverFailed = false;
      loading = true;
      void i18n
        .initialize()
        .then(() => loadRom(romId))
        .catch((error: unknown) => {
          if (romId !== data.romId) return;
          message = getErrorMessage(error, 'rom.messages.loadFailure', 'Failed to load ROM', t);
          loading = false;
        });
    });
  });
</script>

<svelte:head>
	<title>{rom?.title ?? t('rom.title', 'ROM Detail')} · Retroxide</title>
</svelte:head>

<section class="page-shell stack" aria-labelledby="rom-title">
  {#if loading}
    <p role="status">{t('rom.messages.loading', 'Loading...')}</p>
  {:else if rom}
    <article class="rom-card">
      <div class="rom-cover-slot">
        <div class="rom-cover" aria-hidden={coverUrl || editing || uploadingCover ? undefined : 'true'}>
          <SignedImage url={coverUrl} alt={t('rom.cover.alt', 'Cover art for {title}', { title: rom.title })} />
          <!-- Stays while an upload runs, even if the form is closed, so its progress stays visible. -->
          {#if editing || uploadingCover}
            <input bind:this={coverInput} class="visually-hidden" type="file" accept={COVER_TYPES.join(',')} tabindex="-1" aria-hidden="true" onchange={changeCover} />
            <Hint
              type="button"
              class="rom-cover-upload"
              hint={t('rom.cover.hint', 'PNG, JPEG, or WebP, up to 5 MiB. Uploaded as soon as you choose it.')}
              disabled={uploadingCover || scraping || deleting || discBusy}
              aria-busy={uploadingCover}
              onclick={() => coverInput?.click()}
            >
              {uploadingCover ? t('rom.cover.uploading', 'Uploading...') : t('rom.cover.change', 'Upload new cover')}
            </Hint>
          {/if}
        </div>
        {#if editing}
          <ActionButton
            type="button"
            variant="secondary"
            hint={t('rom.cover.chooseHint', 'Pick one of the covers the game databases have of this ROM')}
            disabled={uploadingCover || scraping || deleting || discBusy}
            aria-haspopup="dialog"
            onclick={() => openCoverPicker(false)}
          >
            {t('rom.cover.choose', 'Choose from databases')}
          </ActionButton>
        {/if}
        {#if coverMessage}
          <p class={['rom-cover-message', { 'rom-cover-message--error': coverFailed }]} role={coverFailed ? 'alert' : 'status'}>{coverMessage}</p>
        {/if}
      </div>
      <div class="rom-details" id="rom-details">
        <div class="rom-details__header">
          <h1 id="rom-title">{rom.title}</h1>
          {#if !editing}
            <Hint
              bind:ref={editButton}
              type="button"
              class="rom-edit-button"
              aria-expanded="false"
              aria-controls="rom-details"
              hint={t('rom.edit.hintButton', 'Edit the title and details')}
              onclick={() => (editing = true)}
              disabled={deleting}
            >
              {t('rom.edit.button', 'Edit')}
            </Hint>
          {/if}
        </div>
        {#if editing}
          <RomEditForm {rom} title={editTitle} disabled={discBusy} onsaved={(updated) => void saveEdits(updated)} oncancel={() => void closeEditor()} />
          {#if rom.discs?.length}
            <DiscManager {rom} locked={scraping || deleting || uploadingCover} onbusy={(busy) => (discBusy = busy)} onchanged={discsChanged} />
          {/if}
        {:else}
          {#if multiDisc && rom.discs && current}
            <DiscSwitcher discs={rom.discs} selected={current.number} onselect={(number) => (selectedDisc = number)} />
          {/if}
          <dl class="rom-fields">
            {#each fields as field (field.key)}
              <div class="rom-field">
                <dt>{t(field.key, field.label)}</dt>
                <dd>{field.value}</dd>
              </div>
            {/each}
          </dl>
          {#if rom.verification}
            {const check = $derived(rom.verification)}
            {const datName = $derived(check.dat_game ? plainTitle(check.dat_game) : '')}
            <dl class="rom-fields rom-verification" aria-label={t('rom.verification.title', 'Verification')}>
              <div class="rom-field">
                <dt>{t('rom.verification.title', 'Verification')}</dt>
                <dd><VerificationBadge verification={check} /></dd>
              </div>
              {#if check.dat_game}
                <div class="rom-field">
                  <dt>{t('rom.verification.gameLabel', 'DAT game')}</dt>
                  <dd>{check.dat_game}</dd>
                </div>
              {/if}
              {#if check.dat}
                <div class="rom-field">
                  <dt>{t('rom.verification.datLabel', 'Checked against')}</dt>
                  <dd>{check.dat.version ? `${check.dat.name} · ${check.dat.version}` : check.dat.name}</dd>
                </div>
              {/if}
              {#if multiDisc && rom.discs}
                {#each rom.discs as disc (disc.number)}
                  <div class="rom-field">
                    <dt>{t('rom.verification.disc', 'Disc {number}', { number: disc.number })}</dt>
                    <dd><VerificationBadge verification={disc.verification ?? { status: 'pending', flags: [] }} compact /></dd>
                  </div>
                {/each}
              {/if}
            </dl>
            {#if check.status === 'unknown' && (rom.platform === 'xbox' || rom.platform === 'xbox360')}
              <p class="rom-verification__note">
                {t('rom.verification.xiso', 'Xbox images rebuilt as XISO never match: the DAT lists whole discs. Such a disc is named from its serial instead.')}
              </p>
            {/if}
            {#if check.status === 'verified' && datName && datName !== rom.title}
              <div class="rom-verification__actions">
                <ActionButton
                  type="button"
                  variant="secondary"
                  disabled={discBusy}
                  hint={t('rom.verification.useNameHint', 'Open the editor with the DAT\'s name as the title; nothing changes until you save')}
                  onclick={() => {
                    editTitle = datName;
                    editing = true;
                  }}
                >
                  {t('rom.verification.useName', 'Use the DAT name')}
                </ActionButton>
              </div>
            {/if}
          {/if}
          {#if rom.shelves?.length}
            <div class="rom-field rom-shelves">
              <span class="rom-shelves__label">{t('rom.shelves.label', 'On your shelves')}</span>
              <ul class="rom-chips">
                {#each rom.shelves as shelf (shelf.id)}
                  <li><a class="rom-chip" href={resolve(`/library?shelf=${encodeURIComponent(shelf.id)}`)}>{shelf.name}</a></li>
                {/each}
              </ul>
            </div>
          {/if}
          {#if rom.description}<Markdown class="rom-description" source={rom.description} />{/if}
          {#if rom.links?.length}
            <nav class="rom-links" aria-label={t('rom.links.label', 'More about this game')}>
              <h2 class="rom-links__title">{t('rom.links.label', 'More about this game')}</h2>
              <ul class="rom-chips">
                {#each rom.links as link (link.url)}
                  <li><a class="rom-chip" href={link.url} target="_blank" rel="noopener noreferrer nofollow">{linkName(link.source)} ↗</a></li>
                {/each}
              </ul>
            </nav>
          {/if}
          <!-- Every ROM shows its files' formats and sizes; a title of several discs lists each disc. -->
          <RomMedia title={rom.title} titleScreenUrl={rom.title_screen_url} screenshotUrl={rom.screenshot_url} />
          {#if discs.length}<RomFiles files={discs} selected={current?.number} onrepair={repairDisc} busy={repairRequesting || deleting || discBusy || anyRequested} />{/if}
          {#if currentDisc && currentDisc.format !== 'iso'}<DiscTracks disc={currentDisc} />{/if}
        {/if}
      </div>
      <div class="rom-actions" role="group" aria-label={t('rom.actions.label', 'ROM actions')}>
        {#if currentDisc?.compression_requested}
          <CompressionProgress percent={currentDisc.compression_percent ?? null} />
        {:else if currentDisc?.compression_failed}
          <p class="rom-compress-failed" role="status" title={currentDisc.compression_failed}>
            {t('rom.compressFailed', 'Compression failed: {reason}', { reason: currentDisc.compression_failed })}
          </p>
        {/if}
        <div class="rom-download">
          {#if downloads.length > 1}
            <label class="rom-download__format">
              <span class="visually-hidden">{t('rom.download.format', 'Download format')}</span>
              <Select
                bind:value={downloadFormat}
                disabled={downloading || deleting}
                items={downloads.map((option) => ({ value: option.format, label: formatLabel(option) }))}
              />
            </label>
          {/if}
          <ActionButton type="button" onclick={() => downloadCurrentRom(downloadFormat, discParam)} disabled={downloading || deleting} aria-busy={downloading} hint={t('rom.actions.downloadHint', 'Save this ROM to your device')}>
            {downloading ? t('common.status.downloading', 'Downloading...') : t('rom.actions.download', 'Download')}
          </ActionButton>
          {#if multiDisc}
            <ActionButton type="button" onclick={() => downloadCurrentRom('all')} disabled={downloading || deleting} hint={t('rom.actions.downloadAllHint', 'Save every disc in one .zip file')}>
              {t('rom.actions.downloadAll', 'Download all discs')}
            </ActionButton>
          {/if}
        </div>
        {#if currentDisc?.can_compress || currentDisc?.compression_requested}
          <ActionButton type="button" onclick={compressCurrentRom} disabled={compressing || deleting || discBusy || currentDisc.compression_requested} aria-busy={currentDisc.compression_requested} hint={t('rom.actions.compressHint', 'Compress the disc to CHD in the background; its uploaded files can still be downloaded exactly as they are')}>
            {currentDisc.compression_requested ? t('rom.actions.compressing', 'Compressing to CHD...') : t('rom.actions.compress', 'Compress to CHD')}
          </ActionButton>
        {:else if currentDisc?.can_recompress}
          <ActionButton type="button" onclick={compressCurrentRom} disabled={compressing || deleting || discBusy} hint={t('rom.actions.recompressHint', 'This CHD was made with faster but weaker compression. Compressing it again saves space without changing the game, but slow devices may take longer to read it')}>
            {t('rom.actions.recompress', 'Recompress CHD')}
          </ActionButton>
        {/if}
        <ActionButton type="button" onclick={scrapeCurrentRom} disabled={scraping || deleting || uploadingCover || discBusy} aria-busy={scraping} hint={t('rom.actions.scrapeHint', 'Fetch the title, details, and artwork from online game databases')}>
          {scraping ? t('rom.actions.scraping', 'Scraping...') : t('rom.actions.scrape', 'Scrape')}
        </ActionButton>
        <!-- Only the ROM's uploader or an admin can open this page, which is exactly who may share it. -->
        <ShareButton romId={rom.rom_id} />
        <ActionButton type="button" variant="danger" disabled={deleting || scraping || downloading || discBusy} aria-haspopup="dialog" hint={t('rom.actions.deleteHint', 'Permanently remove this ROM and its file')} onclick={() => { deleteOpen = true; }}>
          {t('rom.actions.delete', 'Delete ROM')}
        </ActionButton>
        <CoverPicker
          bind:open={coverPickerOpen}
          quiet={coverPickerQuiet}
          romId={rom.rom_id}
          title={rom.title}
          onchosen={(updated) => {
            rom = updated;
            message = t('rom.coverPicker.chosen', 'Cover changed.');
          }}
        />
        <ConfirmDialog
          bind:open={deleteOpen}
          title={t('rom.delete.title', 'Delete this ROM?')}
          description={t('rom.delete.description', 'Permanently delete {title}, its stored file, and related records? Shared files still used by other ROMs will be kept. This cannot be undone.', { title: rom.title })}
          confirmLabel={t('rom.delete.confirm', 'Delete permanently')}
          busyLabel={t('rom.actions.deleting', 'Deleting...')}
          busy={deleting}
          onconfirm={deleteCurrentRom}
        />
      </div>
    </article>
  {:else}
    <h1 id="rom-title">{t('rom.title', 'ROM Detail')}</h1>
    <p>{t('rom.messages.empty', 'No ROM data loaded.')}</p>
  {/if}

  <!-- Always present so screen readers announce each new message. -->
  <p class="message" role="status" aria-live="polite">{message}</p>
</section>

<style>
  .rom-verification__actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.75rem;
  }

  .rom-download {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    align-items: stretch;
  }

  .rom-download__format :global(.pixel-select) {
    height: 100%;
    min-height: 2.4rem;
    padding: 0.4rem 0.6rem;
    border: 2px solid var(--pixel-border-strong);
    border-radius: 0.4rem;
    background: var(--pixel-panel);
    color: var(--pixel-text);
    font: inherit;
    font-size: 0.55rem;
  }

  .rom-download__format :global(.pixel-select:focus-visible) {
    outline: 2px solid var(--pixel-focus);
    outline-offset: 2px;
  }

  .visually-hidden {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
  }


  .rom-card {
    display: grid;
    grid-template-columns: minmax(10rem, 16rem) minmax(0, 1fr);
    align-items: start;
    gap: 1.5rem;
    /* Centre the cover, details, and actions as one block; text inside stays left-aligned. The
       explicit width keeps auto margins from shrinking the block to its content. */
    width: 100%;
    max-width: 56rem;
    margin-inline: auto;
  }

  .rom-cover-slot {
    display: grid;
    gap: 0.5rem;
    width: 100%;
    min-width: 0;
  }

  .rom-cover {
    position: relative;
    width: 100%;
    aspect-ratio: 2 / 3;
    background: var(--pixel-surface);
    border-radius: 0.35rem;
    overflow: hidden;
  }
  /* The whole image fits the frame at its own proportions, whatever its size or shape. */
  .rom-cover :global(img) { display: block; width: 100%; height: 100%; object-fit: contain; image-rendering: auto; }

  .rom-cover :global(.rom-cover-upload) {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    width: 100%;
    min-height: 0;
    padding: 0.75rem;
    border: 0;
    border-radius: 0;
    background: rgb(0 0 0 / 72%);
    /* Over the dark scrim in every theme, so the text stays light. */
    color: #f6f6f6;
    font: inherit;
    font-size: 0.55rem;
    line-height: 1.6;
    text-align: center;
    overflow-wrap: anywhere;
    cursor: pointer;
    opacity: 0;
  }

  .rom-cover:hover :global(.rom-cover-upload),
  .rom-cover :global(.rom-cover-upload:focus-visible),
  .rom-cover :global(.rom-cover-upload[aria-busy='true']) {
    opacity: 1;
  }

  /* The cover's frame clips anything outside it, so the focus ring is drawn inside. */
  .rom-cover :global(.rom-cover-upload:focus-visible) {
    outline: 3px solid var(--pixel-focus);
    outline-offset: -3px;
    box-shadow: none;
  }

  .rom-cover :global(.rom-cover-upload:disabled) {
    cursor: not-allowed;
  }

  /* Touch screens cannot hover, so the control stays visible, leaving most of the cover in view. */
  @media (hover: none) {
    .rom-cover :global(.rom-cover-upload) {
      align-items: flex-end;
      background: linear-gradient(transparent 55%, rgb(0 0 0 / 88%) 80%);
      opacity: 1;
    }
  }

  .rom-cover-message {
    margin: 0;
    color: var(--pixel-muted);
    font-size: 0.5rem;
    line-height: 1.6;
    overflow-wrap: anywhere;
  }

  .rom-cover-message--error {
    color: var(--pixel-danger-text);
  }

  .rom-details {
    display: grid;
    gap: 1rem;
    min-width: 0;
    padding: 1.25rem;
    border: 2px solid var(--pixel-window-border, var(--pixel-border));
    border-radius: 0.35rem;
    background: var(--pixel-window, var(--pixel-panel));
    box-shadow: var(--pixel-window-frame, none);
   }
  .rom-details h1 { margin: 0; font-size: 0.9rem; line-height: 1.5; overflow-wrap: anywhere; }

  .rom-details__header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 0.75rem;
  }

  .rom-details__header :global(.rom-edit-button) {
    flex: none;
    min-height: 2rem;
    padding: 0.45rem 0.8rem;
    border: 2px solid var(--pixel-border-strong);
    border-radius: 0.4rem;
    background: transparent;
    color: var(--pixel-text);
    font: inherit;
    font-size: 0.5rem;
    text-transform: uppercase;
    cursor: pointer;
  }

  .rom-details__header :global(.rom-edit-button:hover:not(:disabled)) {
    background: var(--pixel-panel-strong);
  }

  .rom-details__header :global(.rom-edit-button:disabled) {
    opacity: 0.6;
    cursor: not-allowed;
  }

  /* The rows share the list's columns, so every value starts at the same place. */
  .rom-fields { display: grid; grid-template-columns: minmax(6rem, max-content) minmax(0, 1fr); column-gap: 1rem; row-gap: 0.6rem; margin: 0; }
  .rom-fields .rom-field { grid-column: 1 / -1; grid-template-columns: subgrid; }
  .rom-field {
    display: grid;
    grid-template-columns: minmax(6rem, max-content) minmax(0, 1fr);
    gap: 1rem;
    font-size: 0.65rem;
    line-height: 1.6;
  }
  .rom-field dt { color: var(--pixel-muted); }
  .rom-field dd { margin: 0; overflow-wrap: anywhere; }

  .rom-verification__note { margin: 0; color: var(--pixel-muted); font-size: 0.55rem; line-height: 1.7; }
  .rom-shelves { align-items: baseline; }
  .rom-shelves__label { color: var(--pixel-muted); }
  .rom-chips { display: flex; flex-wrap: wrap; gap: 0.4rem; margin: 0; padding: 0; list-style: none; }
  .rom-chip {
    display: inline-block;
    padding: 0.3rem 0.5rem;
    border: 2px solid var(--pixel-border-strong);
    background: var(--pixel-surface-raised);
    color: var(--pixel-text);
    font-size: 0.55rem;
    line-height: 1.4;
    text-decoration: none;
  }
  .rom-chip:hover { background: var(--pixel-panel-strong); }
  .rom-chip:focus-visible { outline: 2px solid var(--pixel-focus); outline-offset: 2px; }
  .rom-links { display: grid; gap: 0.5rem; }
  .rom-links__title { margin: 0; color: var(--pixel-muted); font-size: 0.6rem; font-weight: normal; }

  :global(.rom-description) { margin: 0; color: var(--pixel-muted); font-size: 0.6rem; line-height: 1.8; }

  /* The actions get their own row below the cover and details. */
  .rom-actions { grid-column: 1 / -1; display: flex; flex-wrap: wrap; gap: 0.75rem; }

  /* Status messages line up with the centred block above them; the extra specificity beats
     the shell's paragraph width cap. */
  .page-shell p.message {
    width: 100%;
    max-width: 56rem;
    margin: 0 auto;
    color: var(--pixel-muted);
    font-size: 0.6rem;
    line-height: 1.6;
  }

  /* An empty live region stays in the accessibility tree but takes no space. The selector has to
     outrank the width above, or this box spans the page from an offset and makes it scroll. */
  .page-shell p.message:empty {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }

  /* Phones held sideways: size the cover to the screen height and keep the actions beside it.
     svh, because dvh changes as the address bar collapses, which would resize the cover and the
     card beside it during every scroll. */
  @media (orientation: landscape) and (max-height: 500px) {
    .rom-card { grid-template-columns: auto minmax(0, 1fr); gap: 1rem 1.25rem; }
    .rom-cover-slot { width: min(14rem, calc((100svh - 9rem) * 2 / 3)); }
  }

  @media (max-width: 40rem) {
    .rom-card { grid-template-columns: minmax(0, 1fr); justify-items: center; gap: 1rem; margin-inline: auto; }
    .rom-cover-slot { width: min(100%, 12rem); }
    .rom-cover-message { text-align: center; }
    .rom-details { width: 100%; max-width: 28rem; padding: 1rem; }
    /* The global phone rule centres page titles; this one belongs to the box's left-aligned text. */
    .rom-card .rom-details h1 { font-size: 0.8rem; text-align: start; }
    /* Each label sits above its value. */
    .rom-fields { grid-template-columns: minmax(0, 1fr); }
    .rom-field, .rom-fields .rom-field { grid-template-columns: minmax(0, 1fr); gap: 0.15rem; }
    .rom-actions { display: grid; width: 100%; max-width: 28rem; gap: 0.5rem; }
    .rom-download { display: grid; }
    .rom-download__format :global(.pixel-select) { width: 100%; }
    .rom-actions :global(.action-button) { width: 100%; }
    .page-shell p.message { max-width: 28rem; text-align: center; }
  }
  .rom-compress-failed {
    margin: 0;
    font-size: 0.55rem;
    line-height: 1.6;
    color: var(--pixel-danger-text);
    overflow-wrap: anywhere;
    display: -webkit-box;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
</style>
