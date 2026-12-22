<script lang="ts">
	import ActionButton from '#lib/components/ActionButton.svelte';
	import SetupField from '#lib/components/setup/SetupField.svelte';
	import { updateProfile } from '#lib/api/client.js';
	import { ApiClientError } from '#lib/api/errors.js';
	import type { Profile, UpdateProfileRequest } from '#lib/api/types.js';
	import { getValidationAwareErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		profile: Profile;
		onupdated: (profile: Profile) => void;
	};

	let { profile, onupdated }: Props = $props();

	const t = useTranslate(i18n);
	const MIN_PASSWORD_LENGTH = 8;

	// The form starts from the loaded profile and is reset to it after each save.
	// svelte-ignore state_referenced_locally
	let email = $state(profile.email);
	// svelte-ignore state_referenced_locally
	let username = $state(profile.username ?? '');
	let currentPassword = $state('');
	let newPassword = $state('');
	let confirmPassword = $state('');
	let saving = $state(false);
	let message = $state('');
	let error = $state('');

	const emailChanged = $derived(email.trim() !== profile.email);
	const usernameChanged = $derived(username.trim().toLowerCase() !== (profile.username ?? ''));
	const passwordChanging = $derived(newPassword.length > 0);
	const passwordProblem = $derived.by(() => {
		if (!passwordChanging) return '';
		if (newPassword.length < MIN_PASSWORD_LENGTH) {
			return t('profile.errors.passwordTooShort', 'The new password must be at least {count} characters.', { count: MIN_PASSWORD_LENGTH });
		}
		if (newPassword !== confirmPassword) return t('profile.errors.passwordMismatch', 'The new passwords do not match.');
		return '';
	});
	const canSave = $derived(
		(emailChanged || usernameChanged || passwordChanging) && currentPassword.length > 0 && !passwordProblem && !saving
	);
	const roleLabel = $derived(
		profile.role === 'admin' ? t('profile.roles.admin', 'Administrator') : t('profile.roles.user', 'User')
	);

	async function save(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (!canSave) return;
		saving = true;
		message = '';
		error = '';
		const request: UpdateProfileRequest = { current_password: currentPassword };
		if (emailChanged) request.email = email.trim();
		if (usernameChanged) request.username = username.trim();
		if (passwordChanging) request.new_password = newPassword;
		try {
			const updated = await updateProfile(request);
			onupdated(updated);
			email = updated.email;
			username = updated.username ?? '';
			message = passwordChanging
				? t('profile.messages.passwordChanged', 'Profile saved. Your password changed, so other devices were signed out.')
				: t('profile.messages.saved', 'Profile saved.');
			currentPassword = newPassword = confirmPassword = '';
		} catch (caught) {
			error =
				caught instanceof ApiClientError && caught.code === 'conflict'
					? t('profile.errors.taken', 'That email or username is already used by another account.')
					: getValidationAwareErrorMessage(caught, 'profile.errors.save', 'Failed to save the profile', t);
		} finally {
			saving = false;
		}
	}
</script>

<section class="card stack" aria-labelledby="account-card-title">
	<header class="card__header">
		<div class="card__title">
			<h2 id="account-card-title">{t('profile.account.title', 'Account')}</h2>
			<span class={['role-badge', { 'role-badge--admin': profile.role === 'admin' }]}>{roleLabel}</span>
		</div>
		<p class="card__subtitle">{t('profile.account.subtitle', 'How you sign in. Changing any of it asks for your current password.')}</p>
	</header>

	<form class="stack form" onsubmit={save}>
		<div class="fields">
			<div class="field-cell">
				<SetupField label={t('profile.fields.email', 'Email')} type="email" autocomplete="email" required bind:value={email} />
			</div>
			<div class="field-cell">
				<SetupField
					label={t('profile.fields.username', 'Username')}
					autocomplete="username"
					autocapitalize="none"
					spellcheck="false"
					maxlength={32}
					bind:value={username}
					hint={t('profile.username.hint', 'Optional. Sign in with it instead of your email: 3 to 32 letters, digits, dots, dashes, or underscores.')}
				/>
			</div>
		</div>

		<fieldset class="stack">
			<legend>{t('profile.password.title', 'Change password')}</legend>
			<div class="fields">
				<div class="field-cell">
					<SetupField
						label={t('profile.fields.newPassword', 'New password')}
						type="password"
						autocomplete="new-password"
						bind:value={newPassword}
						hint={t('profile.password.hint', 'Leave empty to keep your current password.')}
					/>
				</div>
				{#if passwordChanging}
					<div class="field-cell">
						<SetupField label={t('profile.fields.confirmPassword', 'Confirm new password')} type="password" autocomplete="new-password" bind:value={confirmPassword} />
					</div>
				{/if}
			</div>
		</fieldset>

		<div class="confirm stack">
			<div class="fields">
				<div class="field-cell">
					<SetupField
						label={t('profile.fields.currentPassword', 'Current password')}
						type="password"
						autocomplete="current-password"
						bind:value={currentPassword}
						hint={t('profile.password.currentHint', 'Required to save any change.')}
					/>
				</div>
			</div>

			{#if passwordProblem}
				<p class="message message--error" role="alert">{passwordProblem}</p>
			{/if}
			{#if error}
				<p class="message message--error" role="alert">{error}</p>
			{/if}
			{#if message}
				<p class="message" role="status">{message}</p>
			{/if}

			<div class="actions">
				<ActionButton type="submit" disabled={!canSave}>
					{saving ? t('common.status.saving', 'Saving...') : t('profile.actions.save', 'Save profile')}
				</ActionButton>
			</div>
		</div>
	</form>

	<p class="card__footnote">{t('profile.fields.userId', 'User ID')}: <span class="mono">{profile.user_id}</span></p>
</section>

<style>
	.card {
		--layout-gap: 1.5rem;
		min-width: 0;
		padding: 1.5rem;
		border: 2px solid var(--pixel-window-border, var(--pixel-border));
		border-radius: 0.35rem;
		background: var(--pixel-window, var(--pixel-panel));
		box-shadow: var(--pixel-window-frame, none);
	}

	.card__header {
		display: grid;
		gap: 0.6rem;
	}

	.card__title {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.75rem;
	}

	h2 {
		margin: 0;
		font-size: 0.85rem;
	}

	.card__subtitle {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.role-badge {
		padding: 0.35rem 0.6rem;
		border-radius: 0.35rem;
		background: var(--pixel-surface);
		color: var(--pixel-muted);
		font-size: 0.5rem;
		text-transform: uppercase;
		letter-spacing: 0.05em;
	}

	.role-badge--admin {
		background: var(--pixel-accent);
		color: var(--pixel-on-accent);
	}

	.form {
		--layout-gap: 1.5rem;
	}

	/* Two fields side by side where there is room. */
	.fields {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 17rem), 1fr));
		align-items: start;
		gap: 1rem 2rem;
	}

	/* A field and its hint stay together in one cell. */
	.field-cell {
		display: grid;
		gap: 0.45rem;
		min-width: 0;
	}

	fieldset,
	.confirm {
		--layout-gap: 1rem;
		min-width: 0;
		margin: 0;
		padding: 1.25rem 0 0;
		border: 0;
		border-top: 2px solid var(--pixel-divider);
	}

	legend {
		float: left;
		width: 100%;
		padding: 0 0 1rem;
		font-size: 0.6rem;
		color: var(--pixel-text);
	}

	.actions {
		display: flex;
		justify-content: flex-end;
	}

	.message {
		margin: 0;
		font-size: 0.55rem;
		line-height: 1.6;
		color: var(--pixel-muted);
	}

	.message--error {
		color: var(--pixel-danger-text);
	}

	.card__footnote {
		margin: 0;
		font-size: 0.45rem;
		color: var(--pixel-muted);
		overflow-wrap: anywhere;
	}

	.mono {
		font-family: ui-monospace, monospace;
		font-size: 0.6rem;
	}
</style>
