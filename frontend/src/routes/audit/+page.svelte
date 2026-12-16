<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount, untrack } from 'svelte';
	import AuditFiltersBar from '#lib/components/audit/AuditFilters.svelte';
	import AuditTable from '#lib/components/audit/AuditTable.svelte';
	import LoadMoreSentinel from '#lib/components/LoadMoreSentinel.svelte';
	import { downloadAuditCsv, listAuditEvents, listUsers } from '#lib/api/client.js';
	import { ApiClientError } from '#lib/api/errors.js';
	import type { AuditEvent, AuditFilters, ManagedUser } from '#lib/api/types.js';
	import { applyFiltersToParams, filtersFromParams, hasFilters } from '#lib/audit/filters.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	const t = useTranslate(i18n);

	const filters = $derived(filtersFromParams(page.url.searchParams));

	let events = $state<AuditEvent[]>([]);
	let users = $state<ManagedUser[]>([]);
	let cursor = $state<string | null>(null);
	let loading = $state(false);
	let ready = $state(false);
	let error = $state('');
	let forbidden = $state(false);
	let exporting = $state(false);
	let exportError = $state('');
	/** Increases with every new filter, so a slow page for an older filter is dropped. */
	let generation = 0;

	const existingUsers = $derived(new Set(users.map((user) => user.id)));

	async function loadPage(reset: boolean): Promise<void> {
		if (loading && !reset) return;
		const current = reset ? ++generation : generation;
		loading = true;
		error = '';
		try {
			const result = await listAuditEvents(filters, reset ? undefined : (cursor ?? undefined));
			if (current !== generation) return;
			events = reset ? result.items : [...events, ...result.items];
			cursor = result.next_cursor;
		} catch (caught) {
			if (current !== generation) return;
			forbidden = caught instanceof ApiClientError && caught.code === 'forbidden';
			error = forbidden
				? t('audit.errors.forbidden', 'Only administrators can read the audit log.')
				: getErrorMessage(caught, 'audit.errors.load', 'Failed to load the audit log', t);
		} finally {
			if (current === generation) loading = false;
		}
	}

	// Every change of filter starts again from the newest event. Loading is untracked: it reads
	// and sets state of its own, which would otherwise run this again, without end.
	$effect(() => {
		void filters;
		if (ready) untrack(() => void loadPage(true));
	});

	function changeFilters(next: AuditFilters): void {
		const params = applyFiltersToParams(page.url.searchParams, next);
		void goto(params.size > 0 ? `/audit?${params.toString()}` : '/audit', { replace: true, reset: false });
	}

	async function exportCsv(): Promise<void> {
		exporting = true;
		exportError = '';
		try {
			const { blob, filename } = await downloadAuditCsv(filters);
			const url = URL.createObjectURL(blob);
			const link = document.createElement('a');
			link.href = url;
			link.download = filename;
			link.click();
			setTimeout(() => URL.revokeObjectURL(url), 0);
		} catch (caught) {
			exportError = getErrorMessage(caught, 'audit.errors.export', 'Failed to export the audit log', t);
		} finally {
			exporting = false;
		}
	}

	onMount(() => {
		void i18n.initialize();
		// The actor filter lists accounts; without them it still filters by an ID in the URL.
		void listUsers()
			.then((list) => (users = list))
			.catch(() => undefined);
		ready = true;
	});
</script>

<svelte:head>
	<title>{t('audit.heading', 'Audit log')} · Retroxide</title>
</svelte:head>

<section class="page-shell" aria-labelledby="audit-title">
	<div class="audit-layout stack">
		<div class="audit-heading">
			<h1 id="audit-title">{t('audit.heading', 'Audit log')}</h1>
			{#if !forbidden}
				<button type="button" class="audit-export" onclick={() => void exportCsv()} disabled={exporting || events.length === 0}>
					{exporting ? t('audit.exporting', 'Exporting...') : t('audit.export', 'Export CSV')}
				</button>
			{/if}
		</div>
		<p class="audit-intro">
			{t('audit.intro', 'Sign-ins, account and settings changes, uploads, and changes to ROMs, newest first. Downloads are not recorded.')}
		</p>

		{#if !forbidden}
			<AuditFiltersBar {filters} {users} onchange={changeFilters} />
		{/if}

		{#if exportError}<p class="page-state page-state--error" role="alert">{exportError}</p>{/if}

		{#if error}
			<p class="page-state page-state--error" role="alert">{error}</p>
		{:else if loading && events.length === 0}
			<p class="page-state" role="status">{t('audit.loading', 'Loading events...')}</p>
		{:else if events.length === 0}
			<p class="page-state" role="status">
				{hasFilters(filters) ? t('audit.emptyFiltered', 'No events match these filters.') : t('audit.empty', 'Nothing has been recorded yet.')}
			</p>
		{:else}
			<AuditTable {events} {existingUsers} />
			{#if cursor}
				<LoadMoreSentinel key={events.length} onvisible={() => void loadPage(false)} />
			{/if}
		{/if}
	</div>
</section>

<style>
	h1 {
		margin: 0;
		font-size: 1.5rem;
	}

	.audit-layout {
		width: 100%;
		max-width: 80rem;
		margin-inline: auto;
	}

	.audit-heading {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 1rem;
	}

	.audit-intro {
		margin: 0;
		font-size: 0.55rem;
		line-height: 1.8;
		color: var(--pixel-muted);
	}

	.audit-export {
		min-height: 2.25rem;
		padding: 0.55rem 1rem;
		border: 0;
		border-radius: 0.4rem;
		background: var(--pixel-accent);
		color: var(--pixel-on-accent);
		font-size: 0.55rem;
		text-transform: uppercase;
		cursor: pointer;
	}

	.audit-export:disabled {
		opacity: 0.6;
		cursor: not-allowed;
	}

	.page-state {
		margin: 0;
		font-size: 0.6rem;
		color: var(--pixel-muted);
	}

	.page-state--error {
		color: var(--pixel-danger-text);
	}

	@media (max-width: 640px) {
		h1 {
			font-size: 1rem;
		}
	}
</style>
