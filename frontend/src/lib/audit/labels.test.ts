import { describe, expect, it } from 'vitest';
import { interpolateTranslation } from '#lib/i18n/catalog.js';
import { actionKey, actionLabel, LABELLED_ACTIONS } from './labels';

const english = (_key: string, fallback: string, values?: Record<string, string | number>) => interpolateTranslation(fallback, values);

// The actions the server records (domain/audit/event.go); each needs a readable name.
const SERVER_ACTIONS = [
	'auth.login', 'auth.login_failed', 'auth.logout', 'auth.sessions_ended', 'account.updated',
	'user.created', 'user.updated', 'user.role_changed', 'user.password_reset', 'user.deleted', 'user.sessions_ended',
	'settings.updated', 'client.created', 'client.revoked', 'upload.accepted', 'upload.duplicate',
	'rom.updated', 'rom.deleted', 'rom.cover_uploaded', 'rom.cover_chosen', 'rom.merged', 'rom.disc_split', 'rom.discs_reordered',
	'rom.disc_removed', 'rom.compress_requested', 'rom.rescrape_requested', 'rom.repair_requested', 'share.created', 'share.redeemed',
	'bios.uploaded', 'bios.updated', 'bios.deleted', 'job.retried', 'job.cancelled', 'job.cleared',
	'job.failed', 'upload.identified', 'rom.scrape_no_match', 'disc.compressed', 'disc.compression_failed', 'storage.low_space',
	'storage.volume_offline', 'storage.volume_online', 'storage.volume_added', 'storage.volume_updated', 'storage.volume_removed',
	'storage.drain_started', 'storage.drain_stopped', 'storage.duplicates_merged', 'storage.drain_finished',
	'dat.imported', 'dat.import_failed', 'dat.deleted', 'rom.bad_dump', 'rom.platforms_moved',
	'webhook.created', 'webhook.updated', 'webhook.deleted', 'webhook.tested'
];

describe('audit action labels', () => {
	it('names every action the server records', () => {
		expect([...LABELLED_ACTIONS].sort()).toEqual([...SERVER_ACTIONS].sort());
	});

	it('shows an unknown action as recorded', () => {
		expect(actionLabel('jobs.retried', english)).toBe('jobs.retried');
		expect(actionLabel('rom.deleted', english)).toBe('ROM deleted');
		expect(actionKey('rom.deleted')).toBe('audit.actions.rom.deleted');
	});
});
