package persistence

type UploadModel struct {
	ID               string  `gorm:"column:id;primaryKey;size:64"`
	UploaderID       string  `gorm:"column:uploader_id;not null;size:255"`
	OriginalFilename string  `gorm:"column:original_filename;not null;size:255"`
	Status           string  `gorm:"column:status;not null;size:32"`
	ErrorMessage     *string `gorm:"column:error_message"`
	ROMID            *string `gorm:"column:rom_id;size:64"`
	BIOS             bool    `gorm:"column:bios;not null"`
	BIOSPlatform     *string `gorm:"column:bios_platform;size:64"`
	BIOSID           *string `gorm:"column:bios_id;size:64"`
}

func (UploadModel) TableName() string { return "upload" }

type UploadSessionModel struct {
	ID         string  `gorm:"column:id;primaryKey;size:64"`
	UploaderID string  `gorm:"column:uploader_id;not null;size:64"`
	Filename   string  `gorm:"column:filename;not null;size:255"`
	MIMEType   *string `gorm:"column:mime_type;size:255"`
	Size       int64   `gorm:"column:size;not null"`
	Received   int64   `gorm:"column:received;not null"`
	HashState  []byte  `gorm:"column:hash_state;not null"`
	UpdatedAt  int64   `gorm:"column:updated_at;not null;autoUpdateTime:false"`
	Part       bool    `gorm:"column:part;not null"`
	BIOS       bool    `gorm:"column:bios;not null"`
	// BIOSPlatform is the platform a session marked as BIOS files is for.
	BIOSPlatform *string `gorm:"column:bios_platform;size:64"`
}

type UploadPartModel struct {
	ID          string `gorm:"column:id;primaryKey;size:64"`
	UploaderID  string `gorm:"column:uploader_id;not null;size:64"`
	Filename    string `gorm:"column:filename;not null;size:255"`
	StoragePath string `gorm:"column:storage_path;not null;type:text"`
	Size        int64  `gorm:"column:size;not null"`
	SHA256      string `gorm:"column:sha256;not null;size:64"`
	SHA1        string `gorm:"column:sha1;not null;size:40"`
	MD5         string `gorm:"column:md5;not null;size:32"`
	CRC32       string `gorm:"column:crc32;not null;size:8"`
	CreatedAt   int64  `gorm:"column:created_at;not null;autoCreateTime:false"`
}

func (UploadPartModel) TableName() string { return "upload_part" }

func (UploadSessionModel) TableName() string { return "upload_session" }

type ROMFileModel struct {
	ID                string  `gorm:"column:id;primaryKey;size:67"`
	SHA256            string  `gorm:"column:sha256;not null;uniqueIndex;size:64"`
	SHA1              string  `gorm:"column:sha1;not null;size:40"`
	MD5               string  `gorm:"column:md5;not null;size:32"`
	CRC32             string  `gorm:"column:crc32;not null;default:00000000;size:8"`
	Size              uint64  `gorm:"column:size;not null"`
	StoragePath       string  `gorm:"column:storage_path;not null;type:text"`
	Format            string  `gorm:"column:format;not null;size:16"`
	DiscIdentity      *string `gorm:"column:disc_identity;size:64"`
	SheetPath         *string `gorm:"column:sheet_path;type:text"`
	CompressRequested bool    `gorm:"column:compress_requested;not null"`
	// CompressFailedReason says why the last compression failed; nil when it has not failed.
	CompressFailedReason *string `gorm:"column:compress_failed_reason;type:text"`
	CompressFailedAt     *string `gorm:"column:compress_failed_at"`
	// The last check against the platform's DAT; DATStatus is nil until the file is checked.
	DATStatus       *string `gorm:"column:dat_status;size:16;index:idx_rom_file_dat_status"`
	DATGame         *string `gorm:"column:dat_game;size:255"`
	DATFlags        *string `gorm:"column:dat_flags;size:255"`
	DATFileID       *int64  `gorm:"column:dat_file_id"`
	VerifiedAt      *string `gorm:"column:verified_at"`
	HeaderlessSHA1  *string `gorm:"column:headerless_sha1;size:40"`
	HeaderlessCRC32 *string `gorm:"column:headerless_crc32;size:8"`
	// DiscSerial is the serial read from the disc itself: nil until looked for, "" for none.
	DiscSerial         *string `gorm:"column:disc_serial;size:32"`
	DiscSerialPlatform *string `gorm:"column:disc_serial_platform;size:64"`
	// DiscXISO tells an Xbox disc image rebuilt from its game partition alone; nil until known.
	DiscXISO *bool `gorm:"column:disc_xiso"`
	// CHDCheck is how a CHD compares with the hashes stored in it; nil until checked.
	CHDCheck *string `gorm:"column:chd_check;size:16"`
}

func (ROMFileModel) TableName() string { return "rom_file" }

type DiscTrackModel struct {
	ROMFileID    string  `gorm:"column:rom_file_id;primaryKey;size:67"`
	Number       int     `gorm:"column:number;primaryKey"`
	Mode         string  `gorm:"column:mode;not null;size:16"`
	SectorBytes  int     `gorm:"column:sector_bytes;not null"`
	Frames       int     `gorm:"column:frames;not null"`
	Pregap       int     `gorm:"column:pregap;not null"`
	PregapStored bool    `gorm:"column:pregap_stored;not null"`
	Postgap      int     `gorm:"column:postgap;not null"`
	Size         int64   `gorm:"column:size;not null"`
	SHA256       string  `gorm:"column:sha256;not null;size:64"`
	SHA1         string  `gorm:"column:sha1;not null;size:40"`
	MD5          string  `gorm:"column:md5;not null;size:32"`
	CRC32        string  `gorm:"column:crc32;not null;size:8"`
	Filename     string  `gorm:"column:filename;not null;size:255"`
	StoragePath  *string `gorm:"column:storage_path;type:text"`
}

func (DiscTrackModel) TableName() string { return "disc_track" }

type ROMModel struct {
	ID              string  `gorm:"column:id;primaryKey;size:64"`
	ROMFileID       string  `gorm:"column:rom_file_id;not null;size:67;index:idx_rom_rom_file_id"`
	UploaderID      string  `gorm:"column:uploader_id;not null;default:system;size:64;index:idx_rom_uploader_id;uniqueIndex:idx_rom_uploader_disc_group,priority:1"`
	Title           string  `gorm:"column:title;not null;size:255"`
	Platform        string  `gorm:"column:platform;not null;size:64;index:idx_rom_platform"`
	Region          *string `gorm:"column:region;size:64"`
	Version         *string `gorm:"column:version;size:64"`
	IdentifiedBy    string  `gorm:"column:identified_by;not null;size:128"`
	Confidence      uint8   `gorm:"column:confidence;not null"`
	CoverArtPath    *string `gorm:"column:cover_art_path;type:text"`
	CoverThumbPath  *string `gorm:"column:cover_thumb_path;type:text"`
	Publisher       *string `gorm:"column:publisher;size:255"`
	ReleaseYear     *string `gorm:"column:release_year;size:16"`
	Genre           *string `gorm:"column:genre;size:64"`
	Description     *string `gorm:"column:description;type:text"`
	TitleScreenPath *string `gorm:"column:title_screen_path;type:text"`
	ScreenshotPath  *string `gorm:"column:screenshot_path;type:text"`
	DiscGroup       *string `gorm:"column:disc_group;size:64;uniqueIndex:idx_rom_uploader_disc_group,priority:2"`
	// Languages is a comma-separated list; Links a JSON array of romdomain.ExternalLink.
	Languages *string `gorm:"column:languages;type:text"`
	Links     *string `gorm:"column:links;type:text"`
	AddedAt   *string `gorm:"column:added_at"`
}

func (ROMModel) TableName() string { return "rom" }

type ROMDiscModel struct {
	ROMID     string `gorm:"column:rom_id;primaryKey;size:64;uniqueIndex:uq_rom_disc_file,priority:1"`
	Number    int    `gorm:"column:number;primaryKey;autoIncrement:false"`
	ROMFileID string `gorm:"column:rom_file_id;not null;size:67;uniqueIndex:uq_rom_disc_file,priority:2;index:idx_rom_disc_rom_file_id"`
	Filename  string `gorm:"column:filename;not null;size:255"`
}

func (ROMDiscModel) TableName() string { return "rom_disc" }

// Timestamp defaults are written in parentheses, default:(CURRENT_TIMESTAMP), so GORM leaves an
// empty field to the database instead of inserting the words "CURRENT_TIMESTAMP".

type JobQueueModel struct {
	ID          uint64  `gorm:"column:id;primaryKey;autoIncrement"`
	Kind        string  `gorm:"column:kind;not null;size:64"`
	UploadID    string  `gorm:"column:upload_id;not null;size:64"`
	ROMFileID   string  `gorm:"column:rom_file_id;not null;size:67"`
	ROMID       *string `gorm:"column:rom_id;size:64"`
	Attempt     uint8   `gorm:"column:attempt;not null"`
	CreatedAt   string  `gorm:"column:created_at;not null;default:(CURRENT_TIMESTAMP);autoCreateTime:false"`
	ClaimedAt   *string `gorm:"column:claimed_at"`
	AvailableAt string  `gorm:"column:available_at;not null"`
}

func (JobQueueModel) TableName() string { return "job_queue" }

type JobDeadLetterModel struct {
	ID             uint64  `gorm:"column:id;primaryKey;autoIncrement"`
	Kind           string  `gorm:"column:kind;not null;size:64"`
	UploadID       string  `gorm:"column:upload_id;not null;size:64"`
	ROMFileID      string  `gorm:"column:rom_file_id;not null;size:67"`
	ROMID          *string `gorm:"column:rom_id;size:64"`
	Attempt        uint8   `gorm:"column:attempt;not null"`
	Reason         string  `gorm:"column:reason;not null;type:text"`
	DeadLetteredAt string  `gorm:"column:dead_lettered_at;not null;default:(CURRENT_TIMESTAMP);autoCreateTime:false"`
}

func (JobDeadLetterModel) TableName() string { return "job_dead_letter" }

type LibraryModel struct {
	ID        string `gorm:"column:id;primaryKey;size:64"`
	UserID    string `gorm:"column:user_id;not null;default:system;size:64;index:idx_library_user_id"`
	Name      string `gorm:"column:name;not null;size:255"`
	CreatedAt string `gorm:"column:created_at;not null;default:(CURRENT_TIMESTAMP);autoCreateTime:false"`
}

func (LibraryModel) TableName() string { return "library" }

type LibraryItemModel struct {
	LibraryID string `gorm:"column:library_id;primaryKey;size:64"`
	ROMID     string `gorm:"column:rom_id;primaryKey;size:64;index:idx_library_item_rom_id"`
}

func (LibraryItemModel) TableName() string { return "library_item" }

type UserModel struct {
	ID           string  `gorm:"column:id;primaryKey;size:64"`
	Email        string  `gorm:"column:email;not null;uniqueIndex;size:255"`
	Username     *string `gorm:"column:username;size:32"`
	PasswordHash string  `gorm:"column:password_hash;not null;size:255"`
	Role         string  `gorm:"column:role;not null;size:32"`
	TokenVersion uint64  `gorm:"column:token_version;not null;default:0"`
	// Locale is the user's chosen interface language; nil follows the browser.
	Locale *string `gorm:"column:locale;size:16"`
	// Font is the user's chosen interface font; nil uses the application default.
	Font *string `gorm:"column:font;size:16"`
	// Theme is the user's chosen interface colour theme; nil uses the application default.
	Theme *string `gorm:"column:theme;size:16"`
	// CoverBadges is whether library covers show the verification badge; nil is on.
	CoverBadges *bool `gorm:"column:cover_badges"`
}

func (UserModel) TableName() string { return "user" }

type ClientModel struct {
	ID        string `gorm:"column:id;primaryKey;size:64"`
	UserID    string `gorm:"column:user_id;not null;size:64;index:idx_client_user_id"`
	Name      string `gorm:"column:name;not null;size:255"`
	TokenHash string `gorm:"column:token_hash;not null;uniqueIndex;size:64"`
}

func (ClientModel) TableName() string { return "client" }

type RefreshTokenModel struct {
	JTI       string `gorm:"column:jti;primaryKey;size:64"`
	UserID    string `gorm:"column:user_id;not null;size:64;index:idx_refresh_tokens_user_id"`
	TokenHash string `gorm:"column:token_hash;not null;uniqueIndex;size:64"`
	ExpiresAt string `gorm:"column:expires_at;not null;autoCreateTime:false"`
	Revoked   bool   `gorm:"column:revoked;not null;default:false"`
	CreatedAt string `gorm:"column:created_at;not null;autoCreateTime:false"`
}

func (RefreshTokenModel) TableName() string { return "refresh_tokens" }

// BIOSModel is a BIOS file: shared by every user, one entry per stored file.
type BIOSModel struct {
	ID           string  `gorm:"column:id;primaryKey;size:64"`
	ROMFileID    string  `gorm:"column:rom_file_id;not null;size:67"`
	UploaderID   string  `gorm:"column:uploader_id;not null;size:64"`
	Platform     string  `gorm:"column:platform;not null;size:64"`
	Filename     string  `gorm:"column:filename;not null;size:255"`
	ExpectedPath *string `gorm:"column:expected_path;type:text"`
	Recognized   bool    `gorm:"column:recognized;not null"`
	Region       *string `gorm:"column:region;size:64"`
	Version      *string `gorm:"column:version;size:64"`
	Model        *string `gorm:"column:model;size:64"`
	ReleaseDate  *string `gorm:"column:release_date;size:16"`
	Note         *string `gorm:"column:note;size:255"`
	CreatedAt    string  `gorm:"column:created_at;not null;default:(CURRENT_TIMESTAMP);autoCreateTime:false"`
}

func (BIOSModel) TableName() string { return "bios" }

// ROMShareLinkModel is a single-use link adding a copy of a ROM to another user's library.
type ROMShareLinkModel struct {
	TokenHash string  `gorm:"column:token_hash;primaryKey;size:64"`
	ROMID     string  `gorm:"column:rom_id;not null;size:64"`
	CreatedBy string  `gorm:"column:created_by;not null;size:64"`
	CreatedAt string  `gorm:"column:created_at;not null;default:(CURRENT_TIMESTAMP);autoCreateTime:false"`
	UsedBy    *string `gorm:"column:used_by;size:64"`
	UsedAt    *string `gorm:"column:used_at"`
}

func (ROMShareLinkModel) TableName() string { return "rom_share_link" }

// AuditEventModel is one recorded action. Names are snapshots taken when it was recorded.
type AuditEventModel struct {
	ID         uint64  `gorm:"column:id;primaryKey;autoIncrement"`
	At         string  `gorm:"column:at;not null"`
	ActorKind  string  `gorm:"column:actor_kind;not null;size:16"`
	ActorID    *string `gorm:"column:actor_id;size:255"`
	ActorName  *string `gorm:"column:actor_name;size:255"`
	Action     string  `gorm:"column:action;not null;size:64"`
	TargetType *string `gorm:"column:target_type;size:32"`
	TargetID   *string `gorm:"column:target_id;size:255"`
	TargetName *string `gorm:"column:target_name;size:255"`
	IP         *string `gorm:"column:ip;size:45"`
	RequestID  *string `gorm:"column:request_id;size:64"`
	Details    *string `gorm:"column:details;type:text"`
}

func (AuditEventModel) TableName() string { return "audit_event" }

type WebhookEndpointModel struct {
	ID        string  `gorm:"column:id;primaryKey;size:64"`
	Name      string  `gorm:"column:name;not null;size:255"`
	Format    string  `gorm:"column:format;not null;size:16"`
	URLHost   string  `gorm:"column:url_host;not null;size:255"`
	Secret    []byte  `gorm:"column:secret;not null"`
	Events    string  `gorm:"column:events;not null;type:text"`
	Enabled   bool    `gorm:"column:enabled;not null"`
	CreatedBy *string `gorm:"column:created_by;size:64"`
	CreatedAt string  `gorm:"column:created_at;not null;autoCreateTime:false"`
	UpdatedAt string  `gorm:"column:updated_at;not null;autoUpdateTime:false"`
}

func (WebhookEndpointModel) TableName() string { return "webhook_endpoint" }

type WebhookDeliveryModel struct {
	ID          uint64  `gorm:"column:id;primaryKey;autoIncrement"`
	EndpointID  string  `gorm:"column:endpoint_id;not null;size:64"`
	EventAction string  `gorm:"column:event_action;not null;size:64"`
	Payload     string  `gorm:"column:payload;not null;type:text"`
	Attempt     uint8   `gorm:"column:attempt;not null"`
	Status      string  `gorm:"column:status;not null;size:16"`
	NextAt      string  `gorm:"column:next_at;not null"`
	ClaimedAt   *string `gorm:"column:claimed_at"`
	LastStatus  *int    `gorm:"column:last_status"`
	LastError   *string `gorm:"column:last_error;type:text"`
	CreatedAt   string  `gorm:"column:created_at;not null;autoCreateTime:false"`
	DeliveredAt *string `gorm:"column:delivered_at"`
}

func (WebhookDeliveryModel) TableName() string { return "webhook_delivery" }

type StorageVolumeModel struct {
	ID           string `gorm:"column:id;primaryKey;size:64"`
	Name         string `gorm:"column:name;not null;size:255"`
	Path         string `gorm:"column:path;not null;type:text"`
	Position     int    `gorm:"column:position;not null"`
	State        string `gorm:"column:state;not null;size:16"`
	ReserveBytes int64  `gorm:"column:reserve_bytes;not null"`
	CreatedAt    string `gorm:"column:created_at;not null;autoCreateTime:false"`
	UpdatedAt    string `gorm:"column:updated_at;not null;autoUpdateTime:false"`
}

func (StorageVolumeModel) TableName() string { return "storage_volume" }

// StorageObjectModel records a stored file that is not on the main volume; a key without a row
// is on the main volume.
type StorageObjectModel struct {
	Key           string `gorm:"column:storage_key;primaryKey;size:67"`
	VolumeID      string `gorm:"column:volume_id;not null;size:64"`
	Size          int64  `gorm:"column:size;not null"`
	PendingDelete bool   `gorm:"column:pending_delete;not null"`
	PlacedAt      string `gorm:"column:placed_at;not null;autoCreateTime:false"`
}

func (StorageObjectModel) TableName() string { return "storage_object" }

type StorageSampleModel struct {
	Day        string `gorm:"column:day;primaryKey;size:10"`
	VolumeID   string `gorm:"column:volume_id;primaryKey;size:64"`
	TotalBytes int64  `gorm:"column:total_bytes;not null"`
	FreeBytes  int64  `gorm:"column:free_bytes;not null"`
	ROMBytes   int64  `gorm:"column:rom_bytes;not null"`
	ImageBytes int64  `gorm:"column:image_bytes;not null"`
	OtherBytes int64  `gorm:"column:other_bytes;not null"`
}

func (StorageSampleModel) TableName() string { return "storage_sample" }

type DATFileModel struct {
	ID         int64   `gorm:"column:id;primaryKey;autoIncrement"`
	Platform   string  `gorm:"column:platform;not null;size:64;index:idx_dat_file_platform_state,priority:1"`
	Source     string  `gorm:"column:source;not null;size:16"`
	Kind       string  `gorm:"column:kind;not null;size:16"`
	Name       string  `gorm:"column:name;not null;size:255"`
	Version    string  `gorm:"column:version;not null;size:255"`
	SHA256     string  `gorm:"column:sha256;not null;size:64"`
	State      string  `gorm:"column:state;not null;size:16;index:idx_dat_file_platform_state,priority:2"`
	Error      *string `gorm:"column:error;type:text"`
	Games      int     `gorm:"column:games;not null"`
	Entries    int     `gorm:"column:entries;not null"`
	Tracks     string  `gorm:"column:tracks;not null;size:8"`
	CreatedBy  *string `gorm:"column:created_by;size:64"`
	ImportedAt *string `gorm:"column:imported_at"`
	UpdatedAt  string  `gorm:"column:updated_at;not null"`
	Reader     int     `gorm:"column:reader;not null"`
}

func (DATFileModel) TableName() string { return "dat_file" }

type DATGameModel struct {
	ID         int64   `gorm:"column:id;primaryKey;autoIncrement"`
	DATFileID  int64   `gorm:"column:dat_file_id;not null;uniqueIndex:idx_dat_game_name,priority:1;index:idx_dat_game_title,priority:1"`
	Name       string  `gorm:"column:name;not null;size:255;uniqueIndex:idx_dat_game_name,priority:2"`
	TitleKey   string  `gorm:"column:title_key;not null;size:255;index:idx_dat_game_title,priority:2"`
	ParentName *string `gorm:"column:parent_name;size:255"`
	// Regions are stored between commas (",USA,Europe,") so one can be found with LIKE.
	Regions string `gorm:"column:regions;not null;size:255"`
	Flags   string `gorm:"column:flags;not null;size:255"`
	Disc    *int   `gorm:"column:disc"`
}

func (DATGameModel) TableName() string { return "dat_game" }

// DATSerialModel is a product code of a game, reduced by rom.SerialKey.
type DATSerialModel struct {
	DATFileID int64  `gorm:"column:dat_file_id;primaryKey;autoIncrement:false"`
	Serial    string `gorm:"column:serial;primaryKey;size:32"`
	DATGameID int64  `gorm:"column:dat_game_id;primaryKey;autoIncrement:false;index:idx_dat_serial_game"`
}

func (DATSerialModel) TableName() string { return "dat_serial" }

type DATEntryModel struct {
	ID        int64  `gorm:"column:id;primaryKey;autoIncrement"`
	DATGameID int64  `gorm:"column:dat_game_id;not null;index:idx_dat_entry_game"`
	DATFileID int64  `gorm:"column:dat_file_id;not null;index:idx_dat_entry_sha1,priority:1;index:idx_dat_entry_crc,priority:1"`
	ROMName   string `gorm:"column:rom_name;not null;size:255"`
	Size      int64  `gorm:"column:size;not null;index:idx_dat_entry_crc,priority:3"`
	CRC32     string `gorm:"column:crc32;not null;size:8;index:idx_dat_entry_crc,priority:2"`
	MD5       string `gorm:"column:md5;not null;size:32"`
	SHA1      string `gorm:"column:sha1;not null;size:40;index:idx_dat_entry_sha1,priority:2"`
	Bad       bool   `gorm:"column:bad;not null"`
}

func (DATEntryModel) TableName() string { return "dat_entry" }

type SchemaMigrationModel struct {
	Version   uint64 `gorm:"column:version;primaryKey"`
	Name      string `gorm:"column:name;not null;size:255"`
	AppliedAt string `gorm:"column:applied_at;not null;default:(CURRENT_TIMESTAMP);autoCreateTime:false"`
}

func (SchemaMigrationModel) TableName() string { return "schema_migration" }
