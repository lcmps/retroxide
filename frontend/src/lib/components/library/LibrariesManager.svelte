<script lang="ts">
	import { resolve } from '$app/paths';
	import { onMount } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { createLibrary, deleteLibrary, listLibraries, renameLibrary } from '#lib/api/client.js';
	import type { Library } from '#lib/api/types.js';
	import { getValidationAwareErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	const t = useTranslate(i18n);

	let libraries = $state<Library[]>([]);
	let loading = $state(true);
	let loadError = $state('');
	let newName = $state('');
	let creating = $state(false);
	/** The library being renamed or asked about deleting, and what is typed for it. */
	let editing = $state<{ id: string; mode: 'rename' | 'delete'; name: string } | null>(null);
	let busy = $state(false);
	let error = $state('');

	const byName = (a: Library, b: Library) => a.name.localeCompare(b.name) || a.library_id.localeCompare(b.library_id);

	function countLabel(count: number): string {
		return count === 1 ? t('libraries.count.one', '1 ROM') : t('libraries.count.other', '{count} ROMs', { count });
	}

	async function load(): Promise<void> {
		loading = true;
		loadError = '';
		try {
			libraries = await listLibraries();
		} catch (caught) {
			loadError = getValidationAwareErrorMessage(caught, 'libraries.errors.load', 'Failed to load the libraries', t);
		} finally {
			loading = false;
		}
	}

	async function create(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		const name = newName.trim();
		if (!name) return;
		creating = true;
		error = '';
		try {
			const created = await createLibrary(name);
			libraries = [...libraries, created].sort(byName);
			newName = '';
		} catch (caught) {
			error = getValidationAwareErrorMessage(caught, 'libraries.errors.create', 'Failed to create the library', t);
		} finally {
			creating = false;
		}
	}

	function start(library: Library, mode: 'rename' | 'delete'): void {
		editing = { id: library.library_id, mode, name: library.name };
		error = '';
	}

	async function saveName(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (!editing) return;
		busy = true;
		error = '';
		try {
			const renamed = await renameLibrary(editing.id, editing.name.trim());
			libraries = libraries.map((library) => (library.library_id === renamed.library_id ? renamed : library)).sort(byName);
			editing = null;
		} catch (caught) {
			error = getValidationAwareErrorMessage(caught, 'libraries.errors.rename', 'Failed to rename the library', t);
		} finally {
			busy = false;
		}
	}

	async function remove(libraryId: string): Promise<void> {
		busy = true;
		error = '';
		try {
			await deleteLibrary(libraryId);
			libraries = libraries.filter((library) => library.library_id !== libraryId);
			editing = null;
		} catch (caught) {
			error = getValidationAwareErrorMessage(caught, 'libraries.errors.delete', 'Failed to delete the library', t);
		} finally {
			busy = false;
		}
	}

	onMount(() => void load());
</script>

<form class="libraries-create" onsubmit={create}>
	<label class="libraries-create__field">
		<span>{t('libraries.create.label', 'New library')}</span>
		<input type="text" bind:value={newName} maxlength="255" autocomplete="off" placeholder={t('libraries.create.placeholder', 'Favourites, RPGs, To play…')} disabled={creating} />
	</label>
	<ActionButton type="submit" disabled={creating || !newName.trim()} aria-busy={creating}>
		{creating ? t('libraries.create.creating', 'Creating...') : t('libraries.create.submit', 'Create')}
	</ActionButton>
</form>

{#if error}<p class="message message--error" role="alert">{error}</p>{/if}

{#if loading}
	<p class="libraries-state" role="status">{t('libraries.loading', 'Loading libraries...')}</p>
{:else if loadError}
	<p class="message message--error" role="alert">{loadError}</p>
{:else if libraries.length === 0}
	<p class="libraries-state" role="status">
		{t('libraries.empty', 'No libraries yet. Name one above, then select ROMs in your library and choose Add to library.')}
	</p>
{:else}
	<ul class="libraries-list" aria-label={t('libraries.title', 'Libraries')}>
		{#each libraries as library (library.library_id)}
			<li class="libraries-item">
				{#if editing?.id === library.library_id && editing.mode === 'rename'}
					<form class="libraries-item__edit" onsubmit={saveName}>
						<label class="libraries-create__field">
							<span>{t('libraries.rename.label', 'Name')}</span>
							<!-- svelte-ignore a11y_autofocus -->
							<input type="text" bind:value={editing.name} maxlength="255" autocomplete="off" disabled={busy} autofocus />
						</label>
						<ActionButton type="submit" disabled={busy || !editing.name.trim()}>{t('libraries.rename.save', 'Save')}</ActionButton>
						<ActionButton type="button" variant="secondary" disabled={busy} onclick={() => (editing = null)}>{t('common.actions.cancel', 'Cancel')}</ActionButton>
					</form>
				{:else}
					<a class="libraries-item__name" href={resolve(`/library?library=${encodeURIComponent(library.library_id)}`)}>{library.name}</a>
					<span class="libraries-item__count">{countLabel(library.rom_count)}</span>
					{#if editing?.id === library.library_id && editing.mode === 'delete'}
						<span class="libraries-item__confirm" role="group" aria-label={t('libraries.delete.ask', 'Delete {name}? Its ROMs stay in your catalog.', { name: library.name })}>
							<span>{t('libraries.delete.ask', 'Delete {name}? Its ROMs stay in your catalog.', { name: library.name })}</span>
							<ActionButton type="button" variant="danger" disabled={busy} onclick={() => void remove(library.library_id)}>{t('libraries.delete.confirm', 'Delete')}</ActionButton>
							<ActionButton type="button" variant="secondary" disabled={busy} onclick={() => (editing = null)}>{t('common.actions.cancel', 'Cancel')}</ActionButton>
						</span>
					{:else}
						<span class="libraries-item__actions">
							<ActionButton type="button" variant="secondary" disabled={busy} aria-label={t('libraries.rename.named', 'Rename {name}', { name: library.name })} onclick={() => start(library, 'rename')}>
								{t('libraries.rename.action', 'Rename')}
							</ActionButton>
							<ActionButton type="button" variant="danger" disabled={busy} aria-label={t('libraries.delete.named', 'Delete {name}', { name: library.name })} onclick={() => start(library, 'delete')}>
								{t('libraries.delete.action', 'Delete')}
							</ActionButton>
						</span>
					{/if}
				{/if}
			</li>
		{/each}
	</ul>
{/if}

<style>
	.libraries-create,
	.libraries-item__edit {
		display: flex;
		flex-wrap: wrap;
		align-items: end;
		gap: 0.75rem;
	}

	.libraries-create__field {
		display: grid;
		flex: 1 1 16rem;
		gap: 0.4rem;
		max-width: 28rem;
	}

	.libraries-create__field span {
		font-size: 0.5rem;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--pixel-muted);
	}

	.libraries-create__field input {
		font-size: 0.6rem;
	}

	.libraries-state {
		margin: 0;
		font-size: 0.6rem;
		line-height: 1.8;
		color: var(--pixel-muted);
	}

	.libraries-list {
		display: grid;
		gap: 0.75rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.libraries-item {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.75rem 1rem;
		padding: 1rem 1.25rem;
		border: 2px solid var(--pixel-window-border, var(--pixel-border));
		border-radius: 0.35rem;
		background: var(--pixel-window, var(--pixel-panel));
		box-shadow: var(--pixel-window-frame, none);
	}

	.libraries-item__name {
		flex: 1 1 12rem;
		min-width: 0;
		font-size: 0.75rem;
		overflow-wrap: anywhere;
	}

	.libraries-item__count {
		font-size: 0.55rem;
		color: var(--pixel-muted);
	}

	.libraries-item__actions,
	.libraries-item__confirm {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
	}

	.libraries-item__confirm > span {
		font-size: 0.55rem;
		line-height: 1.6;
	}

	.libraries-item__edit {
		flex: 1 1 100%;
	}
</style>
