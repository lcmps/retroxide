// The API's types are generated from its Go types: see generated.ts and scripts/tsgen. The ones
// below exist only in the frontend.
import type { DatFlag, JobKind, JobState } from './generated';

export type * from './generated';

export type HealthStatus = 'unknown' | 'ok' | 'unreachable';

/** Signs in with an email or a username. */

/** What a BIOS upload became. */

/** What a share link offers, before it is redeemed. */

/** Marks an upload as BIOS files for a platform. */

export type BiosUploadOptions = { platform: string };

/** A BIOS file, shared by every user. */

export type BiosLabels = Partial<Record<'region' | 'version' | 'model' | 'date' | 'note', string | null>>;

/** One disc of a title, with its own file, tracks and download formats. */

/** How a file's check against its platform's DAT went; pending until it was checked. */

/** What a DAT says of a game besides its match. */

/** The DAT a result comes from. tracks is first when it lists only a disc's first track. */

/** A DAT as administrators see it. */

/** A title missing, or missing some of its discs. */

/** Filters for completeness and the missing list. include adds flagged games back. */

export type CompletenessFilters = {
  region?: string;
  include?: DatFlag[];
};

/**
 * Replaces a ROM's metadata. A null region or version clears it; publisher, release year, genre,
 * and description are kept when omitted and cleared when empty.
 */

/** A short-lived URL the browser can open to stream a ROM download without a bearer token. */

export type DownloadLink = {
  url: string;
  filename: string;
  expiresIn: number;
};

/** A platform present in the library. */

/**
 * Changes the email, password, and/or language. Email and password changes need the current
 * password; an empty locale goes back to following the browser.
 */

/** The interface font: the pixel font, Ubuntu, or the operating system's font. */

/** The interface colour theme; classic is the dark default. The ff7- themes draw gradient windows. */

/** What the web app needs before its first paint, in one request. */

/** An account as administrators see it, with what it holds. */

/** Changes only the fields present; a password resets it and signs the user out everywhere. */

/** One recorded action in the audit log. */

/** Narrows the audit log; empty fields do not filter. Dates are YYYY-MM-DD, both days included. */

export type AuditFilters = {
  /** An action, or a group of them such as "rom.". */
  action?: string;
  actor?: string;
  from?: string;
  to?: string;
};

/** Where a piece of background work stands. */

/** Background work as administrators see it; other is a kind this version does not name. */

/** Counts of work by state, then kind: summary.failed.scrape. */

export type JobsSummary = Record<JobState, Record<JobKind, number>>;

/** What cancelling did: stopped before it ran, stopping now, or too late. */

/** ROMs a bulk action applies to: picked ones, or every ROM a library search matches less some. */

export type RomSelection =
  | { rom_ids: string[] }
  | { filter: { search?: string; platform?: string; library?: string }; exclude?: string[] };

/** What the library can do to many ROMs at once. */

export type BulkAction = 'delete' | 'compress' | 'rescrape' | 'dat_name' | 'library_add' | 'library_remove';

/** A named set of ROMs, such as favourites. */

/** Why a bulk action left a ROM out. */

/** What a selection covers, for confirming an action on it. */

/** How a webhook's deliveries are written. */

/** A webhook endpoint as the server shows it: its host only, never its address or tokens. */

/** A webhook as an administrator writes it; in an update, a field left out keeps its value. */

/** How far moving a volume's files onto the others has got. */

/** One storage volume, with its space and what fills it. */

/** One volume's space on one day. */

/** One of the two files holding a disc stored twice. */

/** A disc stored twice: the copy merging keeps and the one it deletes. */

/** The fields to change; missing ones are kept. */
