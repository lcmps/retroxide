/**
 * The signed-in user's display choices that components read, rather than the page's attributes
 * as the font and theme are. Set from the profile once it arrives; defaults until then.
 */
class DisplayPreferences {
	/** Whether library covers show the verification badge. */
	coverBadges = $state(true);

	/** Takes the choices from a profile, or the defaults with null (on signing out). */
	apply(profile: { cover_badges?: boolean } | null): void {
		this.coverBadges = profile?.cover_badges ?? true;
	}
}

export const display = new DisplayPreferences();
