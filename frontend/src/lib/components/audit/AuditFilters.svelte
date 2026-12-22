<script lang="ts">
	import DateRange from '#lib/components/ui/DateRange.svelte';
	import Select from '#lib/components/ui/Select.svelte';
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

	const actors = $derived.by(() => {
		const items = [{ value: '', label: t('audit.filters.anyone', 'Anyone') }, ...users.map((user) => ({ value: user.id, label: user.username ?? user.email }))];
		// A deleted account still has events; keep it selectable.
		if (filters.actor && !users.some((user) => user.id === filters.actor)) items.push({ value: filters.actor, label: filters.actor });
		return items;
	});

	function set(key: keyof AuditFilters, value: string): void {
		onchange({ ...filters, [key]: value || undefined });
	}
</script>

<form class="audit-filters" aria-label={t('audit.filters.label', 'Filter events')} onsubmit={(event) => event.preventDefault()}>
	<label class="audit-filter">
		<span>{t('audit.filters.action', 'Action')}</span>
		<Select
			value={filters.action ?? ''}
			onchange={(value) => set('action', value)}
			items={[{ value: '', label: t('audit.filters.allActions', 'All actions') }, ...ACTION_GROUPS.map((group) => ({ value: group, label: groupLabel(group, t) }))]}
		/>
	</label>
	<label class="audit-filter">
		<span>{t('audit.filters.actor', 'Who')}</span>
		<Select value={filters.actor ?? ''} onchange={(value) => set('actor', value)} items={actors} />
	</label>
	<div class="audit-filter">
		<DateRange
			label={t('audit.filters.dates', 'Dates')}
			from={filters.from}
			to={filters.to}
			onchange={(from, to) => onchange({ ...filters, from, to })}
		/>
	</div>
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

	.audit-filter span,
	.audit-filter :global(.pixel-dates__label) {
		font-size: 0.5rem;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--pixel-muted);
	}

	.audit-filter :global(.pixel-select),
	.audit-filter :global(.pixel-dates) {
		font-size: 0.6rem;
	}

	.audit-filters__clear {
		font-size: 0.55rem;
		text-transform: uppercase;
		cursor: pointer;
	}
</style>
