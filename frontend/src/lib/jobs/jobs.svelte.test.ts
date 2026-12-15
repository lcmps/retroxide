import { afterEach, describe, expect, it, vi } from 'vitest';
import { interpolateTranslation } from '#lib/i18n/catalog.js';
import type { JobItem, JobsSummary } from '#lib/api/types.js';
import { actionsFor, formatAge, kindFromParam, pollWhileVisible, stateFromParam, stateTotal } from './jobs';

const english = (_key: string, fallback: string, values?: Record<string, string | number>) => interpolateTranslation(fallback, values);

function item(overrides: Partial<JobItem>): JobItem {
	return { id: 'q:1', kind: 'scrape', state: 'queued', attempt: 0, ...overrides };
}

function summary(): JobsSummary {
	const zero = { identify: 0, scrape: 0, compress: 0, other: 0 };
	return { queued: { ...zero }, running: { ...zero }, failed: { ...zero, compress: 2, other: 1 } };
}

describe('job actions', () => {
	it('offers retry and dismiss on failures only', () => {
		expect(actionsFor(item({ state: 'failed', kind: 'identify' }), english)).toEqual({ retry: true, dismiss: true, cancel: false });
	});

	it('cancels queued scrapes and any compression, but never identification or running scrapes', () => {
		expect(actionsFor(item({}), english).cancel).toBe(true);
		expect(actionsFor(item({ kind: 'compress', state: 'running' }), english).cancel).toBe(true);
		expect(actionsFor(item({ kind: 'identify' }), english)).toMatchObject({ cancel: false, cannotCancel: "Identifying is part of the upload and can't be cancelled" });
		expect(actionsFor(item({ state: 'running' }), english)).toMatchObject({ cancel: false, cannotCancel: 'Already running; it will finish shortly' });
		expect(actionsFor(item({ kind: 'other' }), english).cancel).toBe(false);
	});
});

describe('jobs URL state', () => {
	it('reads known states and kinds, and picks the first kind with work', () => {
		expect(stateFromParam('failed')).toBe('failed');
		expect(stateFromParam('done')).toBe('queued');
		expect(kindFromParam('scrape', 'failed', summary())).toBe('scrape');
		expect(kindFromParam(null, 'failed', summary())).toBe('compress');
		expect(kindFromParam('bogus', 'queued', summary())).toBe('identify');
		expect(kindFromParam(null, 'queued', null)).toBe('identify');
		expect(stateTotal(summary(), 'failed')).toBe(3);
	});
});

describe('formatAge', () => {
	it('says how long ago, in the largest whole unit', () => {
		const now = Date.parse('2026-12-15T12:00:00Z');
		expect(formatAge('2026-12-15T11:55:00Z', now, 'en')).toBe('5 minutes ago');
		expect(formatAge('2026-12-15T09:00:00Z', now, 'en')).toBe('3 hours ago');
		expect(formatAge('2026-12-13T12:00:00Z', now, 'en')).toBe('2 days ago');
		expect(formatAge('2026-12-15T11:59:58Z', now, 'en')).toBe('2 seconds ago');
	});
});

describe('pollWhileVisible', () => {
	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	function setVisibility(state: DocumentVisibilityState) {
		vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(state);
		document.dispatchEvent(new Event('visibilitychange'));
	}

	it('stops while hidden, catches up when shown, and stops for good when told', () => {
		vi.useFakeTimers();
		const tick = vi.fn();
		const stop = pollWhileVisible(tick, 2000);
		vi.advanceTimersByTime(4000);
		expect(tick).toHaveBeenCalledTimes(2);
		setVisibility('hidden');
		vi.advanceTimersByTime(10_000);
		expect(tick).toHaveBeenCalledTimes(2);
		setVisibility('visible');
		expect(tick).toHaveBeenCalledTimes(3);
		vi.advanceTimersByTime(2000);
		expect(tick).toHaveBeenCalledTimes(4);
		stop();
		vi.advanceTimersByTime(10_000);
		setVisibility('visible');
		expect(tick).toHaveBeenCalledTimes(4);
	});
});
