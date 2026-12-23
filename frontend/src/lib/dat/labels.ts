import type { DatFlag, DatStatus, FileVerification, RomVerification } from '#lib/api/types.js';
import type { TranslateFunction } from '#lib/i18n/helpers.js';

const DAT_FLAGS: readonly DatFlag[] = ['bad', 'unlicensed', 'aftermarket', 'pirate', 'prototype', 'beta', 'demo', 'sample', 'hack'];

/** Flags whose games completeness leaves out unless asked for; aftermarket games count. */
export const HIDDEN_BY_DEFAULT: readonly DatFlag[] = DAT_FLAGS.filter((flag) => flag !== 'aftermarket');

/** The values the library can be filtered on. */
export const VERIFICATION_FILTERS = ['verified', 'mismatch', 'unknown', 'no_dat', 'unsupported', 'pending', 'flagged'] as const;
export type VerificationFilter = (typeof VERIFICATION_FILTERS)[number];

export function isVerificationFilter(value: string | null | undefined): value is VerificationFilter {
	return (VERIFICATION_FILTERS as readonly string[]).includes(value ?? '');
}

const STATUS_LABELS: Record<DatStatus, string> = {
	verified: 'Verified',
	mismatch: 'Mismatch',
	unknown: 'Unknown dump',
	no_dat: 'No DAT',
	unsupported: 'Cannot be checked',
	pending: 'Not checked yet'
};

const STATUS_HINTS: Record<DatStatus, string> = {
	verified: 'Matches a known good dump.',
	mismatch: 'Some of its files differ from the known good dump it partly matches.',
	unknown: 'Not in the DAT: it may be a hack, a translation, a bad dump, or a game the DAT lacks.',
	no_dat: 'There is no DAT for this platform yet.',
	unsupported: 'Stored compressed (CSO, RVZ, PBP, WBFS or an archive), so its contents cannot be compared with the DAT.',
	pending: 'It will be checked against its DAT shortly.'
};

const FLAG_LABELS: Record<DatFlag, string> = {
	bad: 'Bad dump',
	unlicensed: 'Unlicensed',
	aftermarket: 'Aftermarket',
	pirate: 'Pirate',
	prototype: 'Prototype',
	beta: 'Beta',
	demo: 'Demo',
	sample: 'Sample',
	hack: 'Hack'
};

export function statusLabel(status: DatStatus, t: TranslateFunction): string {
	return t(`dat.status.${status}`, STATUS_LABELS[status]);
}

export function filterLabel(filter: VerificationFilter, t: TranslateFunction): string {
	return filter === 'flagged' ? t('dat.filter.flagged', 'Flagged') : statusLabel(filter, t);
}

export function flagLabel(flag: DatFlag, t: TranslateFunction): string {
	return t(`dat.flag.${flag}`, FLAG_LABELS[flag]);
}

/** Why a file has its status, for the badge's tooltip. */
export function statusHint(verification: FileVerification | RomVerification, t: TranslateFunction): string {
	if (verification.xiso && verification.status === 'unknown') {
		return t('dat.hint.xiso', 'An XISO: an Xbox disc rebuilt from its game files, which no DAT lists, so it cannot be verified. It is named from its serial instead.');
	}
	if (verification.status === 'verified' && verification.dat?.tracks === 'first') {
		return t('dat.hint.firstTrack', "Its data track matches a known good dump; this platform's DAT lists only first tracks.");
	}
	return t(`dat.hint.${verification.status}`, STATUS_HINTS[verification.status]);
}

/** The badge's text: "Data track verified" when only the first track was compared. */
export function badgeLabel(verification: FileVerification | RomVerification, t: TranslateFunction): string {
	if (verification.xiso && verification.status === 'unknown') {
		return t('dat.status.xiso', 'XISO, not verifiable');
	}
	if (verification.status === 'verified' && verification.dat?.tracks === 'first') {
		return t('dat.status.verifiedFirstTrack', 'Data track verified');
	}
	return statusLabel(verification.status, t);
}

/** A DAT game's name without its parenthesised and bracketed tags: "Tetris (World) (Rev 1)" is "Tetris". */
export function plainTitle(name: string): string {
	return name.replace(/\s*[([][^)\]]*[)\]]/g, '').replace(/\s+/g, ' ').trim() || name;
}

export function percent(owned: number, total: number): number {
	return total > 0 ? Math.floor((owned / total) * 1000) / 10 : 0;
}

/** A library cover's verification mark. */
export type CoverMark = { icon: string; tone: 'good' | 'warning' | 'muted'; label: string };

/** The mark a cover shows for a ROM's check: only results worth seeing at a glance, none for the rest. */
export function coverMark(status: string | null | undefined, t: TranslateFunction): CoverMark | null {
	switch (status) {
		case 'verified':
			return { icon: '✓', tone: 'good', label: statusLabel('verified', t) };
		case 'mismatch':
			return { icon: '!', tone: 'warning', label: statusLabel('mismatch', t) };
		case 'unknown':
			return { icon: '?', tone: 'muted', label: statusLabel('unknown', t) };
		default:
			return null;
	}
}
