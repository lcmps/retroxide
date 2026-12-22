<script lang="ts">
	import { onMount } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { getDuplicateDiscs, mergeDuplicateDiscs } from '#lib/api/client.js';
	import type { DuplicateDiscCopy, DuplicateDiscs } from '#lib/api/types.js';
	import { formatBytes } from '#lib/helpers/format.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { storageError } from './errors.js';

	/** Called after a merge, as the storage's figures have changed. */
	let { onmerged }: { onmerged?: () => void } = $props();

	const t = useTranslate(i18n);
	let found = $state<DuplicateDiscs | null>(null);
	let busy = $state(false);
	let confirming = $state(false);
	let error = $state('');
	let done = $state('');

	const mergeable = $derived(found?.items.filter((item) => item.mergeable).length ?? 0);
	const question = $derived(
		mergeable === 1
			? t('storage.duplicates.confirm.one', 'Delete the second copy of 1 disc?')
			: t('storage.duplicates.confirm', 'Delete the second copy of {count} discs?', { count: mergeable })
	);

	onMount(() => {
		void load();
	});

	async function load(): Promise<void> {
		try {
			found = await getDuplicateDiscs();
		} catch {
			// The section stays hidden; the rest of the page does not depend on it.
		}
	}

	async function merge(): Promise<void> {
		confirming = false;
		busy = true;
		error = '';
		try {
			const result = await mergeDuplicateDiscs();
			const values = { count: result.merged, size: formatBytes(result.freed_bytes, i18n.locale) };
			done =
				result.merged === 1
					? t('storage.duplicates.done.one', 'Merged 1 disc and freed {size}.', values)
					: t('storage.duplicates.done', 'Merged {count} discs and freed {size}.', values);
			onmerged?.();
		} catch (caught) {
			error = storageError(caught, 'storage.duplicates.failed', 'Failed to merge the discs', t);
		} finally {
			busy = false;
			await load();
		}
	}

	function format(copy: DuplicateDiscCopy): string {
		if (copy.format === 'tracks') return 'CUE/BIN';
		return copy.format.toUpperCase();
	}

	function titles(copy: DuplicateDiscCopy): string {
		return copy.titles.join(', ') || t('storage.duplicates.unused', 'no ROM');
	}
</script>

{#if found && (found.items.length > 0 || done)}
	<section class="duplicates stack" aria-labelledby="storage-duplicates-title">
		<h3 id="storage-duplicates-title">{t('storage.duplicates.title', 'Discs stored twice')}</h3>
		{#if found.items.length > 0}
			<p class="message">
				{t(
					'storage.duplicates.explain',
					'These discs are kept in two files. Merging keeps the checked CHD, or else the smaller file, and deletes the other. Every ROM keeps its title, owner and libraries, and still downloads in every format.'
				)}
			</p>
			<ul class="rows">
				{#each found.items as item (item.drop.rom_file_id)}
					<li class="row">
						<span class="row__copy">
							<span class="row__format">{format(item.keep)}</span>
							<span class="row__titles">{titles(item.keep)}</span>
						</span>
						<span class="row__copy row__copy--drop">
							<span class="row__format">{format(item.drop)}</span>
							<span class="row__titles">{titles(item.drop)}</span>
						</span>
						<span class="row__value">
							{#if item.mergeable}
								{t('storage.duplicates.frees', 'frees {size}', { size: formatBytes(item.drop.size, i18n.locale) })}
							{:else}
								{t('storage.duplicates.shared', 'one ROM uses both, kept as it is')}
							{/if}
						</span>
					</li>
				{/each}
			</ul>
		{/if}
		{#if error}<p class="message message--error" role="alert">{error}</p>{/if}
		{#if done}<p class="message" role="status">{done}</p>{/if}
		{#if mergeable > 0}
			{#if confirming}
				<span class="confirm" role="group" aria-label={question}>
					<span>{question}</span>
					<ActionButton variant="danger" disabled={busy} onclick={merge}>{t('storage.duplicates.mergeYes', 'Merge')}</ActionButton>
					<ActionButton variant="secondary" onclick={() => (confirming = false)}>{t('storage.duplicates.keep', 'Keep both')}</ActionButton>
				</span>
			{:else}
				<div>
					<ActionButton disabled={busy} onclick={() => (confirming = true)}>
						{t('storage.duplicates.merge', 'Merge and free {size}', { size: formatBytes(found.freeable_bytes, i18n.locale) })}
					</ActionButton>
				</div>
			{/if}
		{/if}
	</section>
{/if}

<style>
	.duplicates {
		--layout-gap: 0.75rem;
		padding-top: 1rem;
		border-top: 2px solid var(--pixel-divider);
	}

	h3 {
		margin: 0;
		font-size: 0.65rem;
	}

	.message {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.message--error {
		color: var(--pixel-danger-text);
	}

	.rows {
		display: grid;
		gap: 0.45rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.row {
		display: grid;
		grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
		align-items: baseline;
		gap: 0.6rem;
		font-size: 0.5rem;
	}

	.row__copy {
		display: flex;
		gap: 0.4rem;
		min-width: 0;
	}

	.row__copy--drop {
		color: var(--pixel-muted);
		text-decoration: line-through;
	}

	.row__format {
		flex: none;
	}

	.row__titles {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.row__value {
		text-align: right;
		color: var(--pixel-muted);
	}

	.confirm {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.6rem;
		font-size: 0.5rem;
	}

	@media (max-width: 40rem) {
		.row {
			grid-template-columns: minmax(0, 1fr);
		}

		.row__value {
			text-align: left;
		}
	}
</style>
