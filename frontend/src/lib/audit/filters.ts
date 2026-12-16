import type { AuditFilters } from '#lib/api/types.js';

/** The action groups the filter offers, by the prefix their actions share. */
export const ACTION_GROUPS = ['auth.', 'account.', 'user.', 'settings.', 'client.', 'upload.', 'rom.', 'share.', 'bios.', 'job.', 'disc.', 'storage.', 'dat.', 'webhook.'] as const;

export type ActionGroup = (typeof ACTION_GROUPS)[number];

const FILTER_KEYS = ['action', 'actor', 'from', 'to'] as const;

const DAY = /^\d{4}-\d{2}-\d{2}$/;

/** Reads the filters from a URL's query; unknown groups and malformed days are ignored. */
export function filtersFromParams(params: Pick<URLSearchParams, 'get'>): AuditFilters {
	const filters: AuditFilters = {};
	const action = params.get('action')?.trim();
	if (action && (ACTION_GROUPS as readonly string[]).includes(action)) filters.action = action;
	const actor = params.get('actor')?.trim();
	if (actor) filters.actor = actor;
	for (const key of ['from', 'to'] as const) {
		const day = params.get(key)?.trim();
		if (day && DAY.test(day)) filters[key] = day;
	}
	return filters;
}

/** Writes filters into a copy of params, removing the ones that are empty. */
export function applyFiltersToParams(params: Pick<URLSearchParams, 'toString'>, filters: AuditFilters): URLSearchParams {
	const next = new URLSearchParams(params.toString());
	for (const key of FILTER_KEYS) {
		const value = filters[key]?.trim();
		if (value) next.set(key, value);
		else next.delete(key);
	}
	return next;
}

/** Whether any filter is set. */
export function hasFilters(filters: AuditFilters): boolean {
	return FILTER_KEYS.some((key) => Boolean(filters[key]?.trim()));
}
