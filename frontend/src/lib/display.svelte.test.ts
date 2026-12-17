import { describe, expect, it } from 'vitest';
import { display } from './display.svelte';

describe('display preferences', () => {
	it('shows cover badges unless the profile turns them off', () => {
		display.apply({ cover_badges: false });
		expect(display.coverBadges).toBe(false);
		display.apply({});
		expect(display.coverBadges).toBe(true);
		display.apply({ cover_badges: false });
		display.apply(null);
		expect(display.coverBadges).toBe(true);
	});
});
