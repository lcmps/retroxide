import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Profile } from '#lib/api/types.js';

const client = vi.hoisted(() => ({ updateProfile: vi.fn() }));
vi.mock('#lib/api/client.js', async (importOriginal) => ({ ...(await importOriginal<object>()), ...client }));

import { display } from '#lib/display.svelte.js';
import { ticked } from '#lib/test/bits.js';
import PreferencesCard from './PreferencesCard.svelte';

const profile: Profile = { user_id: 'usr_1', email: 'player@example.com', username: null, role: 'user', locale: null, font: null, theme: null, cover_badges: true, server_version: 'dev' };

describe('PreferencesCard cover badges', () => {
	beforeEach(() => {
		vi.resetAllMocks();
		display.apply(profile);
	});

	it('turns the badges off for the account and this page', async () => {
		client.updateProfile.mockResolvedValue({ ...profile, cover_badges: false });
		const onupdated = vi.fn();
		render(PreferencesCard, { profile, onupdated });
		const toggle = screen.getByRole('checkbox', { name: 'Verification badges on covers' });
		expect(ticked(toggle)).toBe(true);
		await fireEvent.click(toggle);
		await waitFor(() => expect(client.updateProfile).toHaveBeenCalledWith({ cover_badges: false }));
		expect(await screen.findByText('Saved to your account.')).toBeTruthy();
		expect(display.coverBadges).toBe(false);
		expect(onupdated).toHaveBeenCalled();
	});

	it('puts the box back when saving fails', async () => {
		client.updateProfile.mockRejectedValue(new Error('offline'));
		render(PreferencesCard, { profile, onupdated: vi.fn() });
		const toggle = screen.getByRole('checkbox', { name: 'Verification badges on covers' });
		await fireEvent.click(toggle);
		expect(await screen.findByRole('alert')).toBeTruthy();
		expect(ticked(toggle)).toBe(true);
		expect(display.coverBadges).toBe(true);
	});
});
