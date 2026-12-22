import type { TranslateFunction } from '#lib/i18n/helpers.js';
import type { ActionGroup } from './filters.js';

/** English names of the actions the server records; others are shown as recorded. */
const ACTION_LABELS: Record<string, string> = {
	'auth.login': 'Signed in',
	'auth.login_failed': 'Failed sign-in',
	'auth.logout': 'Signed out',
	'auth.sessions_ended': 'Sessions ended',
	'account.updated': 'Account changed',
	'user.created': 'User created',
	'user.updated': 'User changed',
	'user.role_changed': 'Role changed',
	'user.password_reset': 'Password reset',
	'user.deleted': 'User deleted',
	'user.sessions_ended': 'User signed out everywhere',
	'settings.updated': 'Settings changed',
	'client.created': 'API client created',
	'client.revoked': 'API client revoked',
	'upload.accepted': 'Upload accepted',
	'upload.duplicate': 'Duplicate upload refused',
	'rom.updated': 'ROM edited',
	'rom.deleted': 'ROM deleted',
	'rom.cover_uploaded': 'Cover uploaded',
	'rom.cover_chosen': 'Cover chosen',
	'rom.merged': 'ROMs merged',
	'rom.disc_split': 'Disc split off',
	'rom.discs_reordered': 'Discs reordered',
	'rom.disc_removed': 'Disc removed',
	'rom.compress_requested': 'Compression requested',
	'rom.rescrape_requested': 'Metadata fetch requested',
	'rom.repair_requested': 'CHD repair requested',
	'share.created': 'Share link created',
	'share.redeemed': 'Share link redeemed',
	'bios.uploaded': 'BIOS uploaded',
	'bios.updated': 'BIOS labels changed',
	'bios.deleted': 'BIOS deleted',
	'job.retried': 'Job retried',
	'job.cancelled': 'Job cancelled',
	'job.cleared': 'Failed job cleared',
	'job.failed': 'Job failed',
	'upload.identified': 'Upload identified',
	'rom.scrape_no_match': 'No metadata found',
	'disc.compressed': 'Disc compressed',
	'disc.compression_failed': 'Compression failed',
	'storage.low_space': 'Low disk space',
	'storage.volume_offline': 'Storage offline',
	'storage.volume_online': 'Storage back online',
	'storage.volume_added': 'Storage added',
	'storage.volume_updated': 'Storage changed',
	'storage.volume_removed': 'Storage removed',
	'storage.drain_started': 'Storage emptying started',
	'storage.drain_stopped': 'Storage emptying stopped',
	'storage.duplicates_merged': 'Discs stored twice merged',
	'storage.drain_finished': 'Storage emptied',
	'dat.imported': 'DAT imported',
	'dat.import_failed': 'DAT import failed',
	'dat.deleted': 'DAT deleted',
	'rom.bad_dump': 'Bad dump found',
	'rom.platforms_moved': 'ROMs moved to known platforms',
	'webhook.created': 'Webhook added',
	'webhook.updated': 'Webhook changed',
	'webhook.deleted': 'Webhook deleted',
	'webhook.tested': 'Webhook tested'
};

const GROUP_LABELS: Record<ActionGroup, string> = {
	'auth.': 'Sign-in',
	'account.': 'Own account',
	'user.': 'Users',
	'settings.': 'Settings',
	'client.': 'API clients',
	'upload.': 'Uploads',
	'rom.': 'ROMs',
	'share.': 'Sharing',
	'bios.': 'BIOS',
	'job.': 'Jobs',
	'disc.': 'Discs',
	'storage.': 'Storage',
	'dat.': 'DATs',
	'webhook.': 'Webhooks'
};

/** The translation key of an action's name, such as audit.actions.rom.deleted. */
export function actionKey(action: string): string {
	return `audit.actions.${action}`;
}

export function actionLabel(action: string, t: TranslateFunction): string {
	return t(actionKey(action), ACTION_LABELS[action] ?? action);
}

export function groupLabel(group: ActionGroup, t: TranslateFunction): string {
	return t(`audit.groups.${group.slice(0, -1)}`, GROUP_LABELS[group]);
}

/** Every action with a label, for building translation catalogs and tests. */
export const LABELLED_ACTIONS = Object.keys(ACTION_LABELS);
