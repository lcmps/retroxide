import type { Profile } from '#lib/api/types.js';

/**
 * The signed-in user, as the shell learned it once signed in, for pages that only need to know
 * who is signed in (such as whether they are an administrator) without fetching the profile
 * again. Null until the shell has it, and again after signing out.
 */
class Account {
	profile = $state<Profile | null>(null);

	/** Whether the signed-in user is an administrator; false until the profile arrives. */
	get isAdmin(): boolean {
		return this.profile?.role === 'admin';
	}

	set(profile: Profile | null): void {
		this.profile = profile;
	}
}

export const account = new Account();
