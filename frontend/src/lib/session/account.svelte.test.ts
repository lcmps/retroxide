import { describe, expect, it } from 'vitest';
import type { Profile } from '#lib/api/types.js';
import { account } from './account.svelte.js';

describe('account', () => {
	it('knows an administrator once the profile arrives, and forgets on signing out', () => {
		expect(account.isAdmin).toBe(false);
		account.set({ role: 'admin' } as Profile);
		expect(account.isAdmin).toBe(true);
		account.set({ role: 'user' } as Profile);
		expect(account.isAdmin).toBe(false);
		account.set(null);
		expect(account.profile).toBeNull();
	});
});
