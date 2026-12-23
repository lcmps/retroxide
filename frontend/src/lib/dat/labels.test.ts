import { describe, expect, it } from 'vitest';
import { interpolateTranslation } from '#lib/i18n/catalog.js';
import { badgeLabel, coverMark, isVerificationFilter, percent, plainTitle, statusHint } from './labels';

const english = (_key: string, fallback: string, values?: Record<string, string | number>) => interpolateTranslation(fallback, values);

describe('DAT labels', () => {
	it('says only the data track was checked under a first-track DAT', () => {
		const dat = { name: 'Sony - PlayStation', version: '1', source: 'libretro' as const, tracks: 'first' as const };
		expect(badgeLabel({ status: 'verified', flags: [], dat }, english)).toBe('Data track verified');
		expect(statusHint({ status: 'verified', flags: [], dat }, english)).toMatch(/only first tracks/);
		expect(badgeLabel({ status: 'verified', flags: [], dat: { ...dat, tracks: 'all' } }, english)).toBe('Verified');
		expect(badgeLabel({ status: 'unsupported', flags: [] }, english)).toBe('Cannot be checked');
	});

	it('says an XISO cannot be verified', () => {
		expect(badgeLabel({ status: 'unknown', flags: [], xiso: true }, english)).toBe('XISO, not verifiable');
		expect(statusHint({ status: 'unknown', flags: [], xiso: true }, english)).toMatch(/no DAT lists/);
		expect(badgeLabel({ status: 'unknown', flags: [] }, english)).toBe('Unknown dump');
	});

	it('takes the tags off a DAT name', () => {
		expect(plainTitle('Tetris (World) (Rev 1)')).toBe('Tetris');
		expect(plainTitle('Final Fantasy VII (USA) (Disc 1) [b]')).toBe('Final Fantasy VII');
		expect(plainTitle('(Unl)')).toBe('(Unl)');
	});

	it('knows the library filters and rounds percentages down', () => {
		expect(isVerificationFilter('flagged')).toBe(true);
		expect(isVerificationFilter('bad')).toBe(false);
		expect(isVerificationFilter(null)).toBe(false);
		expect(percent(1, 3)).toBe(33.3);
		expect(percent(2, 3)).toBe(66.6);
		expect(percent(0, 0)).toBe(0);
	});

	it('marks covers only for results worth seeing at a glance', () => {
		expect(coverMark('verified', english)).toEqual({ icon: '✓', tone: 'good', label: 'Verified' });
		expect(coverMark('mismatch', english)?.tone).toBe('warning');
		expect(coverMark('unknown', english)?.icon).toBe('?');
		for (const status of ['pending', 'no_dat', 'unsupported', null, undefined]) {
			expect(coverMark(status, english)).toBeNull();
		}
	});
});
