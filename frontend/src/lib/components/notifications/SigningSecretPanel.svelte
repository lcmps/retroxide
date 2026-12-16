<script lang="ts">
	import ActionButton from '#lib/components/ActionButton.svelte';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = { secret: string; ondismiss: () => void };

	let { secret, ondismiss }: Props = $props();

	const t = useTranslate(i18n);
	let copied = $state(false);

	async function copy(): Promise<void> {
		try {
			await navigator.clipboard.writeText(secret);
			copied = true;
		} catch {
			copied = false;
		}
	}
</script>

<div class="secret stack" role="region" aria-labelledby="signing-secret-title">
	<h3 id="signing-secret-title">{t('notifications.secret.title', 'Signing secret')}</h3>
	<p class="secret__warning">
		{t('notifications.secret.once', "Copy it now: you won't see it again. Rotate it to get a new one.")}
	</p>
	<div class="secret__value">
		<code data-testid="signing-secret">{secret}</code>
		<ActionButton variant="secondary" onclick={copy}>
			{copied ? t('notifications.secret.copied', 'Copied') : t('notifications.secret.copy', 'Copy')}
		</ActionButton>
	</div>
	<p class="secret__help">
		{t(
			'notifications.secret.verify',
			'To check a request, compute HMAC-SHA256 with this secret over the X-Retroxide-Timestamp header, a dot, and the raw body, and compare its hex with X-Retroxide-Signature (after "sha256="). Refuse timestamps more than a few minutes old.'
		)}
	</p>
	<div>
		<ActionButton variant="secondary" onclick={ondismiss}>{t('notifications.secret.done', 'I have copied it')}</ActionButton>
	</div>
</div>

<style>
	.secret {
		--layout-gap: 0.75rem;
		padding: 0.9rem;
		border-left: 0.3rem solid var(--pixel-accent-strong);
		background: var(--pixel-surface);
	}

	h3 {
		margin: 0;
		font-size: 0.6rem;
	}

	.secret__warning,
	.secret__help {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.7;
	}

	.secret__help {
		color: var(--pixel-muted);
	}

	.secret__value {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.6rem;
	}

	code {
		flex: 1 1 16rem;
		min-width: 0;
		padding: 0.55rem 0.7rem;
		border-radius: 0.4rem;
		background: var(--pixel-field);
		font-family: ui-monospace, monospace;
		font-size: 0.7rem;
		overflow-wrap: anywhere;
		user-select: all;
	}
</style>
