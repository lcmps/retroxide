<script lang="ts">
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { Dialog } from 'bits-ui';
	import { onMount, untrack } from 'svelte';
	import ActionButton from '#lib/components/ActionButton.svelte';
	import JobRow from '#lib/components/jobs/JobRow.svelte';
	import LoadMoreSentinel from '#lib/components/LoadMoreSentinel.svelte';
	import { cancelJob, clearFailedJobs, dismissJob, getJobsSummary, listJobs, retryFailedJobs, retryJob } from '#lib/api/client.js';
	import { ApiClientError } from '#lib/api/errors.js';
	import { JOB_KINDS, JOB_STATES } from '#lib/api/schemas.js';
	import type { JobItem, JobKind, JobState, JobsSummary } from '#lib/api/types.js';
	import { kindFromParam, kindLabel, pollWhileVisible, stateFromParam, stateLabel, stateTotal } from '#lib/jobs/jobs.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	const t = useTranslate(i18n);

	let summary = $state<JobsSummary | null>(null);
	const current = $derived(stateFromParam(page.url.searchParams.get('state')));
	const kind = $derived(kindFromParam(page.url.searchParams.get('kind'), current, summary));

	let items = $state<JobItem[]>([]);
	let cursor = $state<string | null>(null);
	let loading = $state(false);
	let ready = $state(false);
	let error = $state('');
	let forbidden = $state(false);
	let message = $state('');
	let now = $state(Date.now());
	/** Items with an action under way, and notes on what an action did. */
	let busy = $state<Record<string, boolean>>({});
	let notes = $state<Record<string, string>>({});
	let bulkBusy = $state(false);
	let clearOpen = $state(false);
	/** Increases with every new list, so a slow page for an older one is dropped. */
	let generation = 0;

	const failedCount = $derived(summary?.failed[kind] ?? 0);

	function href(nextState: JobState, nextKind?: JobKind): string {
		const params = new URLSearchParams({ state: nextState });
		if (nextKind) params.set('kind', nextKind);
		return `${resolve('/jobs')}?${params.toString()}`;
	}

	async function refreshSummary(): Promise<void> {
		try {
			summary = await getJobsSummary();
		} catch (caught) {
			if (caught instanceof ApiClientError && caught.code === 'forbidden') {
				forbidden = true;
				error = t('jobs.errors.forbidden', 'Only administrators can see background jobs.');
			}
		}
	}

	/** Loads the first page again (reset), or the next one. quiet keeps the list shown meanwhile. */
	async function loadPage(reset: boolean, quiet = false): Promise<void> {
		if (forbidden || (loading && !reset)) return;
		const mine = reset ? ++generation : generation;
		if (!quiet) loading = true;
		try {
			const result = await listJobs(current, kind, reset ? undefined : (cursor ?? undefined));
			if (mine !== generation) return;
			items = reset ? result.items : [...items, ...result.items];
			cursor = result.next_cursor;
			error = '';
		} catch (caught) {
			if (mine !== generation) return;
			forbidden = caught instanceof ApiClientError && caught.code === 'forbidden';
			error = forbidden
				? t('jobs.errors.forbidden', 'Only administrators can see background jobs.')
				: getErrorMessage(caught, 'jobs.errors.load', 'Failed to load the jobs', t);
		} finally {
			if (mine === generation) loading = false;
		}
	}

	// A new tab or kind starts from the first page. Loading is untracked: it reads and sets state
	// of its own, which would otherwise run this again, without end.
	$effect(() => {
		void current;
		void kind;
		if (!ready) return;
		untrack(() => {
			notes = {};
			message = '';
			void loadPage(true);
		});
	});

	// The running tab follows progress closely; the others only keep their counts fresh.
	$effect(() => {
		if (!ready) return;
		const running = current === 'running';
		return pollWhileVisible(() => {
			now = Date.now();
			void refreshSummary();
			if (running) void loadPage(true, true);
		}, running ? 2000 : 30_000);
	});

	function drop(item: JobItem): void {
		items = items.filter((entry) => entry.id !== item.id);
	}

	async function act(item: JobItem, action: () => Promise<void>, errorKey: string, fallback: string): Promise<void> {
		busy = { ...busy, [item.id]: true };
		notes = { ...notes, [item.id]: '' };
		try {
			await action();
		} catch (caught) {
			notes = { ...notes, [item.id]: getErrorMessage(caught, errorKey, fallback, t) };
		} finally {
			busy = { ...busy, [item.id]: false };
			void refreshSummary();
		}
	}

	function retry(item: JobItem): void {
		void act(
			item,
			async () => {
				await retryJob(item.id);
				drop(item);
			},
			'jobs.errors.retry',
			'Failed to retry'
		);
	}

	function dismiss(item: JobItem): void {
		void act(
			item,
			async () => {
				await dismissJob(item.id);
				drop(item);
			},
			'jobs.errors.dismiss',
			'Failed to dismiss'
		);
	}

	function cancel(item: JobItem): void {
		void act(
			item,
			async () => {
				const outcome = await cancelJob(item.id);
				if (outcome === 'cancelled') {
					drop(item);
					return;
				}
				notes = {
					...notes,
					[item.id]:
						outcome === 'cancelling'
							? t('jobs.outcomes.cancelling', 'Stopping...')
							: t('jobs.outcomes.completed', 'Too late: this disc finished compressing.')
				};
			},
			'jobs.errors.cancel',
			'Failed to cancel'
		);
	}

	async function retryAll(): Promise<void> {
		await bulk(async () => {
			const count = await retryFailedJobs(kind);
			return t('jobs.bulk.retried', '{count} queued again.', { count });
		}, 'jobs.errors.retry', 'Failed to retry');
	}

	async function clearAll(): Promise<void> {
		await bulk(async () => {
			const count = await clearFailedJobs(kind);
			clearOpen = false;
			return t('jobs.bulk.cleared', '{count} cleared.', { count });
		}, 'jobs.errors.dismiss', 'Failed to dismiss');
	}

	async function bulk(action: () => Promise<string>, errorKey: string, fallback: string): Promise<void> {
		bulkBusy = true;
		message = '';
		try {
			message = await action();
			await Promise.all([refreshSummary(), loadPage(true)]);
		} catch (caught) {
			message = getErrorMessage(caught, errorKey, fallback, t);
		} finally {
			bulkBusy = false;
		}
	}

	onMount(() => {
		void i18n.initialize();
		void refreshSummary().finally(() => (ready = true));
	});
</script>

<svelte:head>
	<title>{t('jobs.heading', 'Jobs')} · Retroxide</title>
</svelte:head>

<section class="page-shell" aria-labelledby="jobs-title">
	<div class="jobs-layout stack">
		<h1 id="jobs-title">{t('jobs.heading', 'Jobs')}</h1>
		<p class="jobs-intro">
			{t('jobs.intro', 'Work Retroxide does in the background: identifying uploads, fetching metadata, and compressing discs.')}
		</p>

		{#if !forbidden}
			<nav class="jobs-tabs" aria-label={t('jobs.statesLabel', 'Job states')}>
				{#each JOB_STATES as entry (entry)}
					<a
						href={href(entry)}
						aria-current={entry === current ? 'page' : undefined}
						class:failed={entry === 'failed' && stateTotal(summary, 'failed') > 0}
					>
						{stateLabel(entry, t)}
						<span class="jobs-count">{stateTotal(summary, entry)}</span>
					</a>
				{/each}
			</nav>
			<div class="jobs-kinds" role="group" aria-label={t('jobs.kindsLabel', 'Kind of work')}>
				{#each JOB_KINDS as entry (entry)}
					{#if entry !== 'other' || (summary?.[current].other ?? 0) > 0}
						<a href={href(current, entry)} aria-current={entry === kind ? 'true' : undefined}>
							{kindLabel(entry, t)}
							<span class="jobs-count">{summary?.[current][entry] ?? 0}</span>
						</a>
					{/if}
				{/each}
			</div>

			{#if current === 'failed' && failedCount > 0}
				<div class="jobs-bulk">
					<ActionButton type="button" variant="secondary" disabled={bulkBusy} onclick={() => void retryAll()}>
						{t('jobs.bulk.retryAll', 'Retry all')}
					</ActionButton>
					<Dialog.Root bind:open={clearOpen}>
						<ActionButton type="button" variant="danger" aria-haspopup="dialog" disabled={bulkBusy} onclick={() => (clearOpen = true)}>
							{t('jobs.bulk.clearAll', 'Clear all')}
						</ActionButton>
						<Dialog.Portal>
							<Dialog.Overlay class="jobs-dialog-overlay" />
							<Dialog.Content class="jobs-dialog">
								<Dialog.Title class="jobs-dialog-title">
									{t('jobs.bulk.clearTitle', 'Clear {count} failures?', { count: failedCount })}
								</Dialog.Title>
								<Dialog.Description class="jobs-dialog-description">
									{t('jobs.bulk.clearDescription', 'They are forgotten without being retried. The uploads and discs they were about are not changed.')}
								</Dialog.Description>
								<div class="jobs-dialog-actions">
									<ActionButton type="button" variant="secondary" disabled={bulkBusy} onclick={() => (clearOpen = false)}>
										{t('common.actions.cancel', 'Cancel')}
									</ActionButton>
									<ActionButton type="button" variant="danger" disabled={bulkBusy} onclick={() => void clearAll()}>
										{t('jobs.bulk.clearConfirm', 'Clear failures')}
									</ActionButton>
								</div>
							</Dialog.Content>
						</Dialog.Portal>
					</Dialog.Root>
				</div>
			{/if}
			{#if message}<p class="page-state" role="status">{message}</p>{/if}
		{/if}

		{#if error}
			<p class="page-state page-state--error" role="alert">{error}</p>
		{:else if loading && items.length === 0}
			<p class="page-state" role="status">{t('jobs.loading', 'Loading jobs...')}</p>
		{:else if items.length === 0}
			<p class="page-state" role="status">
				{current === 'failed'
					? t('jobs.empty.failed', 'No failures.')
					: current === 'running'
						? t('jobs.empty.running', 'Nothing running.')
						: t('jobs.empty.queued', 'Nothing queued.')}
			</p>
		{:else}
			<ul class="jobs-list">
				{#each items as item (item.id)}
					<JobRow
						{item}
						{now}
						busy={busy[item.id] ?? false}
						note={notes[item.id] || undefined}
						onretry={retry}
						oncancel={cancel}
						ondismiss={dismiss}
					/>
				{/each}
			</ul>
			{#if cursor}
				<LoadMoreSentinel key={items.length} onvisible={() => void loadPage(false)} />
			{/if}
		{/if}
	</div>
</section>

<style>
	h1 {
		margin: 0;
		font-size: 1.5rem;
	}

	.jobs-layout {
		width: 100%;
		max-width: 64rem;
		margin-inline: auto;
	}

	.jobs-intro {
		margin: 0;
		font-size: 0.55rem;
		line-height: 1.8;
		color: var(--pixel-muted);
	}

	.jobs-tabs,
	.jobs-kinds,
	.jobs-bulk {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}

	.jobs-tabs a,
	.jobs-kinds a {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
		padding: 0.55rem 0.9rem;
		border: 2px solid var(--pixel-border-strong);
		border-radius: 0.4rem;
		color: var(--pixel-text);
		font-size: 0.55rem;
		text-decoration: none;
		text-transform: uppercase;
	}

	.jobs-kinds a {
		padding: 0.4rem 0.7rem;
		border-width: 1px;
		font-size: 0.5rem;
	}

	.jobs-tabs a[aria-current],
	.jobs-kinds a[aria-current] {
		background: var(--pixel-accent);
		border-color: var(--pixel-accent);
		color: var(--pixel-on-accent);
	}

	.jobs-tabs a.failed:not([aria-current]) .jobs-count {
		color: var(--pixel-danger-text);
	}

	.jobs-count {
		font-variant-numeric: tabular-nums;
		opacity: 0.85;
	}

	.jobs-list {
		margin: 0;
		padding: 0;
		list-style: none;
		border: 2px solid var(--pixel-border-strong);
		border-radius: 0.4rem;
		background: var(--pixel-panel);
	}

	.page-state {
		margin: 0;
		font-size: 0.6rem;
		color: var(--pixel-muted);
	}

	.page-state--error {
		color: var(--pixel-danger-text);
	}

	:global(.jobs-dialog-overlay) {
		position: fixed;
		inset: 0;
		z-index: 50;
		background: rgb(0 0 0 / 75%);
	}

	:global(.jobs-dialog) {
		position: fixed;
		inset: 50% auto auto 50%;
		transform: translate(-50%, -50%);
		z-index: 51;
		width: min(32rem, calc(100% - 2rem));
		padding: 1.5rem;
		border-radius: 0.4rem;
		background: var(--pixel-window, var(--pixel-panel));
		color: var(--pixel-text);
		box-shadow: var(--pixel-window-frame, none);
	}

	:global(.jobs-dialog-title) {
		margin: 0;
		font-size: 0.85rem;
		line-height: 1.6;
	}

	:global(.jobs-dialog-description) {
		margin: 1rem 0;
		font-size: 0.6rem;
		line-height: 1.8;
	}

	.jobs-dialog-actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: 0.75rem;
	}

	@media (max-width: 640px) {
		h1 {
			font-size: 1rem;
		}
	}
</style>
