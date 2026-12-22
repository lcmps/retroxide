package rom

import (
	"context"
	"slices"
	"strings"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

const (
	maxROMListLimit = 100
	// maxSearchLength bounds search terms; titles are at most 255 characters.
	maxSearchLength = 100
)

type romListReader interface {
	ListROMsWithFiles(ctx context.Context, limit int, filter ROMFilter) ([]romdomain.ROMWithFile, error)
	// CountROMs counts what a listing with filter returns over all its pages.
	CountROMs(ctx context.Context, filter ROMFilter) (uint64, error)
}

type ListROMService struct {
	repository romListReader
	images     ImageSigner
}

func NewListROMService(repository romListReader) *ListROMService {
	return &ListROMService{repository: repository}
}

// WithImageLinks signs the image URLs of listed ROMs for the requester.
func (service *ListROMService) WithImageLinks(images ImageSigner) *ListROMService {
	service.images = images
	return service
}

// VerificationFilters are the values the library can be filtered by verification on.
var VerificationFilters = []string{"verified", "mismatch", "unknown", "no_dat", "unsupported", "pending", "flagged"}

// List returns the catalog visible to requester: everything for broad-access roles, only their own uploads otherwise.
func (service *ListROMService) List(ctx context.Context, requester identity.Requester, request ListRequest) (ROMListResponseDTO, error) {
	limit := request.Limit
	if limit <= 0 {
		return ROMListResponseDTO{}, fault.Validation("limit must be greater than zero")
	}
	if limit > maxROMListLimit {
		limit = maxROMListLimit
	}
	if request.Search != nil && len([]rune(*request.Search)) > maxSearchLength {
		return ROMListResponseDTO{}, fault.Validation("search must be at most 100 characters")
	}
	if request.Identified != nil && !*request.Identified {
		return ROMListResponseDTO{Item: []ROMSummaryDTO{}}, nil
	}

	sort, err := parseSort(request.Sort, request.Order)
	if err != nil {
		return ROMListResponseDTO{}, err
	}
	if request.Verification != nil && !slices.Contains(VerificationFilters, *request.Verification) {
		return ROMListResponseDTO{}, fault.Validation("verification must be one of " + strings.Join(VerificationFilters, ", "))
	}
	filter := ROMFilter{Sort: sort, Platform: request.Platform, Search: request.Search, Verification: request.Verification, Library: request.Library}
	if request.Cursor != nil {
		if filter.After, err = decodeCursor(*request.Cursor, sort); err != nil {
			return ROMListResponseDTO{}, err
		}
	}
	if !requester.HasBroadAccess() {
		filter.UploaderID = &requester.UserID
	}
	rows, err := service.repository.ListROMsWithFiles(ctx, limit, filter)
	if err != nil {
		return ROMListResponseDTO{}, err
	}
	var nextCursor *string
	if len(rows) > limit {
		pivot := encodeCursor(rows[limit-1].ROM, sort)
		nextCursor = &pivot
		rows = rows[:limit]
	}

	var sign ImageSign
	if service.images != nil {
		sign = func(romID string) string { return service.images.SignImage(requester, romID) }
	}
	items := make([]ROMSummaryDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, Summarize(row, sign))
	}
	response := ROMListResponseDTO{Item: items, NextCursor: nextCursor}
	// Only the first page is counted, so paging through costs nothing more.
	if request.Cursor == nil {
		total, err := service.repository.CountROMs(ctx, filter)
		if err != nil {
			return ROMListResponseDTO{}, err
		}
		response.Total = &total
	}
	return response, nil
}

// Summarize maps a ROM and its content hash to the summary shape used in listings; sign, when
// set, signs its image URLs.
func Summarize(row romdomain.ROMWithFile, sign ImageSign) ROMSummaryDTO {
	token := signFor(sign, row.ROM.ID)
	return ROMSummaryDTO{
		ROMID:         row.ROM.ID,
		Title:         row.ROM.Identity.Title,
		Platform:      row.ROM.Identity.Platform,
		PlatformName:  romdomain.PlatformName(row.ROM.Identity.Platform),
		SHA256:        row.SHA256,
		CoverArtURL:   imageURL(row.ROM.ID, "cover", row.ROM.Identity.CoverArtPath, token),
		CoverThumbURL: coverThumbURL(row.ROM, token),
		DiscCount:     max(row.DiscCount, 1),
		Verification:  row.DATStatus,
	}
}

// Platforms lists the platforms of the ROMs the requester can see, and those with BIOS files
// (shared by everyone), ordered by display name.
func (service *Service) Platforms(ctx context.Context, requester identity.Requester) ([]PlatformDTO, error) {
	var uploaderID *string
	if !requester.HasBroadAccess() {
		uploaderID = &requester.UserID
	}
	counts, err := service.repository.ListPlatforms(ctx, uploaderID)
	if err != nil {
		return nil, err
	}
	platforms := make([]PlatformDTO, 0, len(counts))
	for _, count := range counts {
		platforms = append(platforms, PlatformDTO{Key: count.Platform, Name: romdomain.PlatformName(count.Platform), ROMCount: count.Count, BIOSCount: count.BIOSCount})
	}
	slices.SortFunc(platforms, func(a, b PlatformDTO) int {
		// Unknown sorts last; the rest alphabetically.
		if aUnknown, bUnknown := romdomain.IsUnknownPlatform(a.Key), romdomain.IsUnknownPlatform(b.Key); aUnknown != bUnknown {
			if aUnknown {
				return 1
			}
			return -1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return platforms, nil
}

// PlatformCatalog lists every known platform by display name, with no ROM counts.
func (*Service) PlatformCatalog() []PlatformDTO {
	known := romdomain.Platforms()
	catalog := make([]PlatformDTO, 0, len(known))
	for _, platform := range known {
		catalog = append(catalog, PlatformDTO{Key: platform.Key, Name: platform.Name})
	}
	slices.SortFunc(catalog, func(a, b PlatformDTO) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return catalog
}
