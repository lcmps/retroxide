import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import VerificationBadge from './VerificationBadge.svelte';

describe('VerificationBadge', () => {
	it('shows a verified dump with its flags as tags', () => {
		const { container } = render(VerificationBadge, { verification: { status: 'verified', dat_game: 'Pirate Game (Unl)', flags: ['pirate', 'unlicensed'] } });
		expect(screen.getByText('Verified')).toBeTruthy();
		expect(screen.getByText('Pirate')).toBeTruthy();
		expect(screen.getByText('Unlicensed')).toBeTruthy();
		expect(container.querySelector('.badge--good')).toBeTruthy();
	});

	it('warns of a mismatch and of a known bad dump', () => {
		const { container, unmount } = render(VerificationBadge, { verification: { status: 'mismatch', flags: [] } });
		expect(container.querySelector('.badge--warning')?.textContent).toMatch(/Mismatch/);
		unmount();
		const bad = render(VerificationBadge, { verification: { status: 'verified', flags: ['bad'] } });
		expect(bad.container.querySelector('.badge--warning')).toBeTruthy();
		expect(screen.getByText('Bad dump')).toBeTruthy();
	});

	it('explains a muted status, and leaves flags out when compact', () => {
		const { container } = render(VerificationBadge, { verification: { status: 'unsupported', flags: ['hack'] }, compact: true });
		const badge = container.querySelector('.badge--muted');
		expect(badge?.getAttribute('title')).toMatch(/Stored compressed/);
		expect(screen.queryByText('Hack')).toBeNull();
	});
});
