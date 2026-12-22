import type { JobItem, JobKind, JobState, JobsSummary } from '#lib/api/types.js';
import { JobKindValues, JobStateValues } from '#lib/api/generated.js';

type Translate = (key: string, fallback: string, values?: Record<string, string | number>) => string;

const STATE_LABELS: Record<JobState, string> = { queued: 'Queued', running: 'Running', failed: 'Failed' };
const KIND_LABELS: Record<JobKind, string> = { identify: 'Identify', scrape: 'Metadata', compress: 'Compression', other: 'Other' };

export function stateLabel(state: JobState, t: Translate): string {
	return t(`jobs.states.${state}`, STATE_LABELS[state]);
}

export function kindLabel(kind: JobKind, t: Translate): string {
	return t(`jobs.kinds.${kind}`, KIND_LABELS[kind]);
}

/** Reads the state from the URL, defaulting to queued. */
export function stateFromParam(value: string | null): JobState {
	return (JobStateValues as readonly (string | null)[]).includes(value) ? (value as JobState) : 'queued';
}

/** Reads the kind from the URL; without one, the first kind with work in state, else identify. */
export function kindFromParam(value: string | null, state: JobState, summary: JobsSummary | null): JobKind {
	if ((JobKindValues as readonly (string | null)[]).includes(value)) return value as JobKind;
	return JobKindValues.find((kind) => (summary?.[state][kind] ?? 0) > 0) ?? 'identify';
}

/** Adds up a state's counts across kinds. */
export function stateTotal(summary: JobsSummary | null, state: JobState): number {
	return summary ? JobKindValues.reduce((total, kind) => total + summary[state][kind], 0) : 0;
}

export type JobActions = {
	retry: boolean;
	dismiss: boolean;
	cancel: boolean;
	/** Why cancelling is not offered, for work that cannot be stopped. */
	cannotCancel?: string;
};

/** Which actions an item offers, following what the server allows. */
export function actionsFor(item: JobItem, t: Translate): JobActions {
	if (item.state === 'failed') return { retry: true, dismiss: true, cancel: false };
	if (item.kind === 'compress') return { retry: false, dismiss: false, cancel: true };
	if (item.kind === 'identify') {
		return { retry: false, dismiss: false, cancel: false, cannotCancel: t('jobs.cannotCancel.identify', "Identifying is part of the upload and can't be cancelled") };
	}
	if (item.state === 'running') {
		return { retry: false, dismiss: false, cancel: false, cannotCancel: t('jobs.cannotCancel.running', 'Already running; it will finish shortly') };
	}
	return { retry: false, dismiss: false, cancel: item.kind === 'scrape' };
}

const AGE_UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
	['day', 86_400],
	['hour', 3_600],
	['minute', 60]
];

/** How long ago iso was, in words: "5 minutes ago". */
export function formatAge(iso: string, now: number, locale: string): string {
	const seconds = Math.round((Date.parse(iso) - now) / 1000);
	const format = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' });
	for (const [unit, size] of AGE_UNITS) {
		if (Math.abs(seconds) >= size) return format.format(Math.trunc(seconds / size), unit);
	}
	return format.format(seconds, 'second');
}

/**
 * Calls tick every interval while the page is visible, and once more as soon as it becomes
 * visible again. Returns a function that stops it.
 */
export function pollWhileVisible(tick: () => void, interval: number): () => void {
	let timer: ReturnType<typeof setInterval> | null = null;
	const start = () => {
		if (timer === null) timer = setInterval(tick, interval);
	};
	const stop = () => {
		if (timer !== null) clearInterval(timer);
		timer = null;
	};
	const onVisibility = () => {
		if (document.visibilityState === 'visible') {
			tick();
			start();
		} else {
			stop();
		}
	};
	if (document.visibilityState === 'visible') start();
	document.addEventListener('visibilitychange', onVisibility);
	return () => {
		stop();
		document.removeEventListener('visibilitychange', onVisibility);
	};
}
