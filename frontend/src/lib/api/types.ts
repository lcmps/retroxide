// The API's types are generated from its Go types: see generated.ts and scripts/tsgen. The ones
// below exist only in the frontend.
import type { DatFlag, JobKind, JobState } from './generated';

export type * from './generated';

/** Marks an upload as BIOS files for a platform. */
export type BiosUploadOptions = { platform: string };

export type BiosLabels = Partial<Record<'region' | 'version' | 'model' | 'date' | 'note', string | null>>;

/** Filters for completeness and the missing list. include adds flagged games back. */
export type CompletenessFilters = {
  region?: string;
  include?: DatFlag[];
};

/** A short-lived URL the browser can open to stream a ROM download without a bearer token. */
export type DownloadLink = {
  url: string;
  filename: string;
  expiresIn: number;
};

/** Narrows the audit log; empty fields do not filter. Dates are YYYY-MM-DD, both days included. */
export type AuditFilters = {
  /** An action, or a group of them such as "rom.". */
  action?: string;
  actor?: string;
  from?: string;
  to?: string;
};

/** Counts of work by state, then kind: summary.failed.scrape. */
export type JobsSummary = Record<JobState, Record<JobKind, number>>;

/** ROMs a bulk action applies to: picked ones, or every ROM a library search matches less some. */
export type RomSelection =
  | { rom_ids: string[] }
  | { filter: { search?: string; platform?: string; library?: string }; exclude?: string[] };

/** What the library can do to many ROMs at once. */
export type BulkAction = 'delete' | 'compress' | 'rescrape' | 'dat_name' | 'library_add' | 'library_remove';
