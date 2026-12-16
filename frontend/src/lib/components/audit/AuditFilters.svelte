<script lang="ts">
	import type { AuditFilters, ManagedUser } from '#lib/api/types.js';
	import { ACTION_GROUPS, hasFilters } from '#lib/audit/filters.js';
	import { groupLabel } from '#lib/audit/labels.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		filters: AuditFilters;
		/** Accounts to pick an actor from. */
		users: ManagedUser[];
		onchange: (filters: AuditFilters) => void;
	};

	let { filters, users, onchange }: Props = $props();

	const t = useTranslate(i18n);

	function set(key: keyof AuditFilters, value: string): void {
		onchange({ ...filters, [key]: value || undefined });
	}
</script>

<form class="audit-filters" aria-label={t('audit.filters.label', 'Filter events')} onsubmit={(event) => event.preventDefault()}>
	<label class="audit-filter">
		<span>{t('audit.filters.action', 'Action')}</span>
		<select value={filters.action ?? ''} onchange={(event) => set('action', event.currentTarget.value)}>
			<option value="">{t('audit.filters.allActions', 'All actions')}</option>
			{#each ACTION_GROUPS as group (group)}
				<option value={group}>{groupLabel(group, t)}</option>
			{/each}
		</select>
	</label>
	<label class="audit-filter">
		<span>{t('audit.filters.actor', 'Who')}</span>
		<select value={filters.actor ?? ''} onchange={(event) => set('actor', event.currentTarget.value)}>
			<option value="">{t('audit.filters.anyone', 'Anyone')}</option>
			{#each users as user (user.id)}
				<option value={user.id}>{user.username ?? user.email}</option>
			{/each}
			{#if filters.actor && !users.some((user) => user.id === filters.actor)}
				<!-- A deleted account still has events; keep it selectable. -->
				<option value={filters.actor}>{filters.actor}</option>
			{/if}
		</select>
	</label>
	<label class="audit-filter">
		<span>{t('audit.filters.from', 'From')}</span>
		<input type="date" value={filters.from ?? ''} max={filters.to} onchange={(event) => set('from', event.currentTarget.value)} />
	</label>
	<label class="audit-filter">
		<span>{t('audit.filters.to', 'To')}</span>
		<input type="date" value={filters.to ?? ''} min={filters.from} onchange={(event) => set('to', event.currentTarget.value)} />
	</label>
	{#if hasFilters(filters)}
		<button type="button" class="audit-filters__clear" onclick={() => onchange({})}>
			{t('audit.filters.clear', 'Clear filters')}
		</button>
	{/if}
</form>

<style>
	.audit-filters {
		display: flex;
		flex-wrap: wrap;
		align-items: end;
		gap: 0.75rem 1rem;
	}

	.audit-filter {
		display: grid;
		gap: 0.4rem;
		min-width: min(100%, 11rem);
	}

	.audit-filter span {
		font-size: 0.5rem;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--pixel-muted);
	}

	.audit-filter select,
	.audit-filter input {
		font-size: 0.6rem;
	}

	.audit-filters__clear {
		font-size: 0.55rem;
		text-transform: uppercase;
		cursor: pointer;
	}
</style>
