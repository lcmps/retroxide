export type HealthStatus = 'unknown' | 'ok' | 'unreachable';

export type ApiError = {
  code: string;
  message: string;
  request_id?: string;
};

export type RomSummary = {
  rom_id: string;
  title: string;
  /** Platform key; the value to filter listings by. */
  platform: string;
  /** Platform display name. */
  platform_name: string;
  sha256: string;
  cover_art_url?: string | null;
  /** A small copy of the cover, for grids of many ROMs. */
  cover_thumb_url?: string | null;
  /** How many discs the ROM has; 1 when the API sends none. */
  disc_count: number;
  /** The first disc's check against its platform's DAT; null until it was checked. */
  verification?: DatStatus | null;
};

export type RomListResponse = {
  item: RomSummary[];
  next_cursor: string | null;
  /** How many ROMs match over every page; only the first page carries it. */
  total?: number | null;
};

/** Signs in with an email or a username. */
export type LoginRequest = {
  login: string;
  password: string;
};

export type SessionResponse = {
  access_token: string;
  refresh_token: string;
  token_type: string;
  expires_in: number;
};

export type UploadState = 'processing' | 'completed' | 'failed';

export type UploadAcceptedResponse = {
  upload_id: string;
  status: UploadState;
};

export type UploadStatusResponse = {
  upload_id: string;
  status: UploadState;
  rom_id: string | null;
  error: string | null;
  /** Set when the upload became a BIOS file instead of a game. */
  bios_id?: string | null;
  bios?: BiosUploadResult | null;
};

/** What a BIOS upload became. */
export type BiosUploadResult = {
  platform: string;
  platform_name: string;
  region: string | null;
  version: string | null;
  recognized: boolean;
};

/** What a share link offers, before it is redeemed. */
export type SharePreview = {
  title: string;
  platform: string;
  platform_name: string;
  disc_count: number;
  has_cover: boolean;
  /** The viewer already has this ROM, so adding it would be refused. */
  already_in_library: boolean;
};

/** Marks an upload as BIOS files for a platform. */
export type BiosUploadOptions = { platform: string };

/** A BIOS file, shared by every user. */
export type Bios = {
  bios_id: string;
  platform: string;
  platform_name: string;
  /** The name it was uploaded with. */
  filename: string;
  /** Where emulators look for it; the uploaded name when not recognized. */
  expected_path: string;
  recognized: boolean;
  region: string | null;
  version: string | null;
  model: string | null;
  date: string | null;
  note: string | null;
  size: number;
  sha256: string;
  sha1: string;
  md5: string;
  crc32: string;
  /** Whether the viewer may label or delete it. */
  can_modify: boolean;
};

export type BiosLabels = Partial<Record<'region' | 'version' | 'model' | 'date' | 'note', string | null>>;

export type RomHash = {
  sha256: string;
  sha1: string;
  md5: string;
  crc32?: string;
};

export type RomDetail = {
  rom_id: string;
  title: string;
  platform: string;
  platform_name: string;
  region: string | null;
  version: string | null;
  publisher?: string | null;
  release_year?: string | null;
  genre?: string | null;
  description?: string | null;
  cover_art_url?: string | null;
  title_screen_url?: string | null;
  screenshot_url?: string | null;
  hash: RomHash;
  /** A CD or GD-ROM image's storage and tracks. */
  disc?: RomDisc | null;
  /** The formats the ROM downloads in, the one it was uploaded in first. */
  downloads?: DownloadOption[];
  /** Each disc of the title, in order; a single-disc ROM has one, and an old cached response none. */
  discs?: RomDiscEntry[];
  /** The check against the platform's DAT; for several discs, the worst of theirs. Absent until checked. */
  verification?: RomVerification | null;
};

/** One disc of a title, with its own file, tracks and download formats. */
export type RomDiscEntry = {
  number: number;
  rom_file_id: string;
  filename: string;
  size: number;
  hash: RomHash;
  /** The product code read from the disc itself, such as SLUS-20312. */
  serial?: string;
  /** How a CHD compares with the hashes stored in it; absent for other files and until checked. repairing is a mismatch being corrected. */
  chd_check?: 'ok' | 'mismatch' | 'repairing' | 'damaged' | 'unavailable';
  disc?: RomDisc | null;
  downloads?: DownloadOption[];
  /** This disc's own check against the DAT; absent until checked. */
  verification?: FileVerification | null;
};

/** How a file's check against its platform's DAT went; pending until it was checked. */
export type DatStatus = 'verified' | 'mismatch' | 'unknown' | 'no_dat' | 'unsupported' | 'pending';

/** What a DAT says of a game besides its match. */
export type DatFlag = 'bad' | 'unlicensed' | 'aftermarket' | 'pirate' | 'prototype' | 'beta' | 'demo' | 'sample' | 'hack';

export type DatSource = 'libretro' | 'upload';

/** The DAT a result comes from. tracks is first when it lists only a disc's first track. */
export type DatSummary = {
  name: string;
  version: string;
  source: DatSource;
  tracks: 'first' | 'all';
};

export type FileVerification = {
  status: DatStatus;
  /** The DAT's name for the game matched. */
  dat_game?: string;
  flags: DatFlag[];
  dat?: DatSummary | null;
  verified_at?: string | null;
};

export type RomVerification = FileVerification & { tracks?: 'first' | 'all' };

/** A DAT as administrators see it. */
export type DatFile = {
  id: number;
  platform: string;
  platform_name: string;
  source: DatSource;
  kind: 'no-intro' | 'redump' | 'other';
  name: string;
  version: string;
  state: 'pending' | 'importing' | 'active' | 'failed' | 'retired';
  /** Why the import failed. */
  error?: string;
  games: number;
  entries: number;
  tracks: 'first' | 'all';
  imported_at: string | null;
  updated_at: string;
};

export type DatListing = {
  items: DatFile[];
  /** Platforms in use without a DAT; libretro says whether one can be downloaded. */
  missing: { platform: string; platform_name: string; libretro: boolean }[];
  /** Whether DATs are downloaded from libretro. */
  download: boolean;
};

export type PlatformCompleteness = {
  platform: string;
  platform_name: string;
  owned: number;
  total: number;
  dat: DatSummary;
};

export type MissingGame = {
  name: string;
  regions: string[];
  flags: DatFlag[];
  /** The disc number, absent for a game of one file. */
  disc?: number;
};

/** A title missing, or missing some of its discs. */
export type MissingTitle = {
  title: string;
  discs?: number;
  missing_discs?: number[];
  games: MissingGame[];
};

export type MissingPage = {
  platform: string;
  dat: DatSummary;
  items: MissingTitle[];
  next_cursor: string | null;
};

/** Filters for completeness and the missing list. include adds flagged games back. */
export type CompletenessFilters = {
  region?: string;
  include?: DatFlag[];
};

export type DownloadFormat = 'file' | 'chd' | 'tracks' | 'iso' | 'all';

export type DownloadOption = {
  format: DownloadFormat;
  /** The downloaded file's extension, such as .chd, .iso, .zip, or .sfc. */
  extension: string;
  /** What a .zip of tracks holds: cue or gdi. */
  sheet?: 'cue' | 'gdi';
};

export type UploadOptions = {
  /** Whether discs can be compressed to CHD. */
  disc_compression: boolean;
  disc_compression_default: boolean;
};

export type RomDisc = {
  /** chd for a CHD image (CD or DVD); tracks for a sheet with its track files; iso for an ISO image kept as uploaded. */
  format: 'chd' | 'tracks' | 'iso';
  tracks: RomDiscTrack[];
  /** Whether the disc can be compressed to CHD now. */
  can_compress: boolean;
  /** Whether this is a CHD made with weaker settings, which compressing again should make smaller. */
  can_recompress?: boolean;
  /** Whether the disc is waiting to be, or being, compressed. */
  compression_requested: boolean;
  /** How far along compressing is; 100 while the result is checked, absent while waiting. */
  compression_percent?: number;
  /** Why the last compression failed, until compression is asked again. */
  compression_failed?: string;
};

export type RomDiscTrack = {
  number: number;
  mode: string;
  size: number;
  sha1: string;
  md5: string;
  crc32: string;
};

/**
 * Replaces a ROM's metadata. A null region or version clears it; publisher, release year, genre,
 * and description are kept when omitted and cleared when empty.
 */
export type UpdateRomRequest = {
  title: string;
  platform: string;
  region: string | null;
  version: string | null;
  publisher?: string;
  release_year?: string;
  genre?: string;
  description?: string;
};

/** A short-lived URL the browser can open to stream a ROM download without a bearer token. */
export type DownloadLink = {
  url: string;
  filename: string;
  expiresIn: number;
};

export type DatabaseDriver = 'sqlite' | 'mysql';

export type MySQLConnection = {
  host: string;
  port: number;
  user: string;
  password: string;
  database: string;
};

export type SetupLockedField = 'db_driver' | 'sqlite_path' | 'mysql' | 'storage_root';

export type SetupStatus = {
  required: boolean;
  defaults?: {
    db_driver: DatabaseDriver;
    sqlite_path: string;
    mysql: MySQLConnection;
    storage_root: string;
  };
  locked?: SetupLockedField[];
};

export type SetupRequest = {
  db_driver: DatabaseDriver;
  sqlite_path: string;
  mysql: MySQLConnection;
  storage_root: string;
  admin_email: string;
  admin_password: string;
};

/** A platform present in the library. */
export type Platform = {
  /** The value to filter ROM listings by. */
  key: string;
  name: string;
  rom_count: number;
  /** BIOS files on the platform; a platform can have BIOS files and no games. */
  bios_count: number;
};

export type UserRole = 'admin' | 'user';

export type Profile = {
  user_id: string;
  email: string;
  /** Optional sign-in name; null when the user signs in by email only. */
  username: string | null;
  role: UserRole | string;
  /** The chosen interface language; null follows the browser. */
  locale: string | null;
  /** The chosen interface font; null uses the application default. */
  font: UIFont | null;
  /** The chosen interface colour theme; null uses the application default. */
  theme: UITheme | null;
  /** Whether library covers show the verification badge; servers before it leave it out. */
  cover_badges?: boolean;
  /** The release the server is, such as v0.18.4, or "dev"; servers before it leave it out. */
  server_version?: string;
};

/**
 * Changes the email, password, and/or language. Email and password changes need the current
 * password; an empty locale goes back to following the browser.
 */
export type UpdateProfileRequest = {
  email?: string;
  /** An empty string removes the username. */
  username?: string;
  current_password?: string;
  new_password?: string;
  locale?: string;
  /** An interface font, or an empty string for the application default. */
  font?: UIFont | '';
  /** An interface theme, or an empty string for the application default. */
  theme?: UITheme | '';
  /** Whether library covers show the verification badge. */
  cover_badges?: boolean;
};

export type UpdateProfileResponse = {
  profile: Profile;
  /** Present after a password change, which ends every other session. */
  session: SessionResponse | null;
};

export type SettingSource = 'default' | 'config_file' | 'environment';

/** The interface font: the pixel font, Ubuntu, or the operating system's font. */
export type UIFont = 'pixel' | 'ubuntu' | 'system';

/** The interface colour theme; classic is the dark default. The ff7- themes draw gradient windows. */
export type UITheme =
  | 'classic'
  | 'light'
  | 'phosphor'
  | 'amber'
  | 'ff7-classic'
  | 'ff7-mako'
  | 'ff7-crimson'
  | 'ff7-amethyst'
  | 'ff7-midnight'
  | 'ff7-gold';

export type Appearance = {
  font: UIFont;
  theme: UITheme;
};

/** What the web app needs before its first paint, in one request. */
export type Bootstrap = {
  setup_required: boolean;
  appearance: Appearance;
  /** The signed-in account, or null for an anonymous request. */
  profile: Profile | null;
};

export type SettingOption = {
  value: string;
  label: string;
};

export type AppSetting = {
  key: string;
  label: string;
  description: string;
  group: string;
  value: string;
  /** A saved value that applies after the next restart. */
  pending_value: string | null;
  source: SettingSource;
  editable: boolean;
  /** Live settings apply as soon as they are saved. */
  live: boolean;
  /** Allowed values, for settings with a fixed set of choices. */
  options?: SettingOption[];
};

export type SettingsResponse = {
  item: AppSetting[];
  can_edit: boolean;
  restart_required: boolean;
};

/** An account as administrators see it, with what it holds. */
export type ManagedUser = {
  id: string;
  email: string;
  username: string | null;
  role: UserRole;
  rom_count: number;
  storage_bytes: number;
  upload_count: number;
  active_sessions: number;
  platforms: Platform[];
  /** The signed-in administrator, who cannot delete or demote themselves. */
  is_self: boolean;
};

export type CreateUserRequest = {
  email: string;
  username?: string;
  password: string;
  role: UserRole;
};

/** Changes only the fields present; a password resets it and signs the user out everywhere. */
export type UpdateUserRequest = {
  email?: string;
  username?: string;
  role?: UserRole;
  password?: string;
};

export type DeleteUserResponse = {
  transferred_roms: number;
  transferred_libraries: number;
  transferred_uploads: number;
};

/** One recorded action in the audit log. */
export type AuditEvent = {
  id: number;
  /** When it happened, as an RFC 3339 time in UTC. */
  at: string;
  actor_kind: 'user' | 'client' | 'system' | 'anonymous';
  actor_id?: string;
  /** The actor's email when the event was recorded; it outlives the account. */
  actor_name?: string;
  action: string;
  target_type?: string;
  target_id?: string;
  /** What the target was called when the event was recorded. */
  target_name?: string;
  ip?: string;
  request_id?: string;
  details?: Record<string, unknown>;
};

export type AuditPage = {
  items: AuditEvent[];
  next_cursor: string | null;
};

/** Narrows the audit log; empty fields do not filter. Dates are YYYY-MM-DD, both days included. */
export type AuditFilters = {
  /** An action, or a group of them such as "rom.". */
  action?: string;
  actor?: string;
  from?: string;
  to?: string;
};

/** Where a piece of background work stands. */
export type JobState = 'queued' | 'running' | 'failed';

/** Background work as administrators see it; other is a kind this version does not name. */
export type JobKind = 'identify' | 'scrape' | 'compress' | 'other';

export type JobItem = {
  /** q:<id> a queued job, dl:<id> a failed one, cmp:<file id> a disc compression. */
  id: string;
  kind: JobKind;
  state: JobState;
  rom_id?: string;
  rom_title?: string;
  platform?: string;
  filename?: string;
  /** The uploader's email, while their account exists. */
  uploader?: string;
  attempt: number;
  reason?: string;
  /** How far along a running compression is. */
  percent?: number;
  /** RFC 3339 times in UTC. */
  enqueued_at?: string;
  failed_at?: string;
};

export type JobsPage = {
  items: JobItem[];
  next_cursor: string | null;
};

/** Counts of work by state, then kind: summary.failed.scrape. */
export type JobsSummary = Record<JobState, Record<JobKind, number>>;

/** What cancelling did: stopped before it ran, stopping now, or too late. */
export type CancelOutcome = 'cancelled' | 'cancelling' | 'completed';

/** ROMs a bulk action applies to: picked ones, or every ROM a library search matches less some. */
export type RomSelection =
  | { rom_ids: string[] }
  | { filter: { search?: string; platform?: string; library?: string }; exclude?: string[] };

/** What the library can do to many ROMs at once. */
export type BulkAction = 'delete' | 'compress' | 'rescrape' | 'dat_name' | 'library_add' | 'library_remove';

/** A named set of ROMs, such as favourites. */
export type Library = {
  library_id: string;
  name: string;
  /** How many of its ROMs the signed-in user can see. */
  rom_count: number;
};

/** Why a bulk action left a ROM out. */
export type BulkSkipCode =
  | 'not_found'
  | 'not_compressible'
  | 'already_requested'
  | 'not_in_library'
  | 'not_verified'
  | 'already_named'
  | 'failed';

export type BulkResult = {
  done: number;
  skipped: { id: string; code: BulkSkipCode }[];
};

/** What a selection covers, for confirming an action on it. */
export type BulkPreview = {
  roms: number;
  discs: number;
  /** The stored size; a zip can differ. */
  bytes: number;
  /** Discs that can be compressed and are not already waiting to be. */
  compressible: number;
  /** ROMs applying DAT names would change. */
  dat_names: number;
  /** Selected ROMs that are gone or not the requester's. */
  skipped: number;
};

/** How a webhook's deliveries are written. */
export type WebhookFormat = 'generic' | 'discord' | 'ntfy' | 'gotify';

export type WebhookDeliveryStatus = 'pending' | 'delivered' | 'failed';

/** A webhook endpoint as the server shows it: its host only, never its address or tokens. */
export type Webhook = {
  id: string;
  name: string;
  format: WebhookFormat;
  host: string;
  events: string[];
  enabled: boolean;
  has_token: boolean;
  /** False when its secrets were sealed under another server secret and must be entered again. */
  readable: boolean;
  last_delivery: { status: WebhookDeliveryStatus; at: string } | null;
  created_at: string;
  updated_at: string;
  /** Shown once: when a generic webhook is created or its secret is rotated. */
  signing_secret?: string;
};

/** A webhook as an administrator writes it; in an update, a field left out keeps its value. */
export type WebhookInput = {
  name?: string;
  format?: WebhookFormat;
  url?: string;
  /** An empty token removes the stored one. */
  token?: string;
  events?: string[];
  enabled?: boolean;
};

export type WebhookDelivery = {
  id: number;
  event: string;
  subject?: string;
  status: WebhookDeliveryStatus;
  attempt: number;
  last_status: number | null;
  last_error?: string;
  created_at: string;
  delivered_at: string | null;
  next_at: string | null;
};

export type WebhookDeliveryPage = {
  items: WebhookDelivery[];
  next_cursor: string | null;
};

export type WebhookTestResult = {
  ok: boolean;
  status?: number;
  error?: string;
};

export type StorageVolumeState = 'active' | 'draining' | 'retired';

/** How far moving a volume's files onto the others has got. */
export type StorageDrain = {
  moved: number;
  moved_bytes: number;
  left: number;
  left_bytes: number;
  failed: number;
  last_error?: string;
  /** Why the move is waiting: no_room, offline or error. */
  paused?: string;
  done: boolean;
};

/** One storage volume, with its space and what fills it. */
export type StorageVolume = {
  id: string;
  name: string;
  path: string;
  main: boolean;
  position: number;
  state: StorageVolumeState;
  online: boolean;
  /** Why it is offline: missing, no_marker, wrong_marker, read_only or error. */
  reason?: string;
  measured: boolean;
  total_bytes: number;
  free_bytes: number;
  reserve_bytes: number;
  system_reserve_bytes: number;
  room_bytes: number;
  rom_bytes: number;
  image_bytes: number;
  other_bytes: number;
  files: number;
  measured_at: string | null;
  drain: StorageDrain | null;
};

export type StoragePlatformUsage = {
  platform: string;
  name: string;
  bytes: number;
  files: number;
};

export type StorageSnapshot = {
  volumes: StorageVolume[];
  platforms: StoragePlatformUsage[];
  /** Space left for new files on every volume together; null until measured. */
  room_for_new_files: number | null;
};

/** One volume's space on one day. */
export type StorageHistoryPoint = {
  day: string;
  volume_id: string;
  total_bytes: number;
  free_bytes: number;
  rom_bytes: number;
  image_bytes: number;
  other_bytes: number;
};

/** One of the two files holding a disc stored twice. */
export type DuplicateDiscCopy = {
  rom_file_id: string;
  /** chd, tracks (CUE/BIN) or iso. */
  format: string;
  size: number;
  /** The titles of the ROMs using this copy. */
  titles: string[];
};

/** A disc stored twice: the copy merging keeps and the one it deletes. */
export type DuplicateDisc = {
  keep: DuplicateDiscCopy;
  drop: DuplicateDiscCopy;
  /** False when a ROM uses both copies; such a disc is left as it is. */
  mergeable: boolean;
};

export type DuplicateDiscs = {
  items: DuplicateDisc[];
  /** The space merging every mergeable disc frees. */
  freeable_bytes: number;
};

export type MergedDuplicates = {
  merged: number;
  freed_bytes: number;
};

/** The fields to change; missing ones are kept. */
export type StorageVolumeInput = {
  name?: string;
  path?: string;
  reserve_bytes?: number;
  position?: number;
};
