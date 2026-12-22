package fault

import (
	"errors"
	"fmt"
)

type Code string

const (
	CodeValidation           Code = "validation_error"
	CodeUnauthorized         Code = "unauthorized"
	CodeForbidden            Code = "forbidden"
	CodeNotFound             Code = "not_found"
	CodeConflict             Code = "conflict"
	CodeNotCancellable       Code = "not_cancellable"
	CodeNotCompressible      Code = "not_compressible"
	CodeTooMany              Code = "too_many"
	CodeROMAlreadyExists     Code = "rom_already_exists"
	CodeBIOSAlreadyExists    Code = "bios_already_exists"
	CodeAlreadyInLibrary     Code = "already_in_library"
	CodeUploadTooLarge       Code = "upload_too_large"
	CodeUnsupportedUpload    Code = "upload_type_not_allowed"
	CodeUnsupportedMediaType Code = "unsupported_media_type"
	CodeUpstreamUnavailable  Code = "upstream_unavailable"
	CodeRateLimited          Code = "rate_limited"
	CodeInsufficientStorage  Code = "insufficient_storage"
	CodeStorageOffline       Code = "storage_offline"
	CodePlatformRequired     Code = "platform_required"
	CodeInternal             Code = "internal_error"
	CodeInvalidCredentials   Code = "invalid_credentials"
	CodeInvalidRefreshToken  Code = "invalid_refresh_token"
	CodeInvalidDownloadLink  Code = "invalid_download_link"
	CodeSetupRequired        Code = "setup_required"
)

type Error struct {
	Code              Code
	Message           string
	ExistingROMFileID *string
	ExistingBIOSID    *string
	SHA256            *string
	Cause             error
}

func (appError *Error) Error() string {
	if appError.Cause != nil {
		return fmt.Sprintf("%s: %v", appError.Code, appError.Cause)
	}
	return appError.Message
}

func (appError *Error) Unwrap() error { return appError.Cause }

func Validation(message string) *Error { return &Error{Code: CodeValidation, Message: message} }
func Unauthorized() *Error             { return &Error{Code: CodeUnauthorized, Message: "unauthorized"} }
func Forbidden() *Error                { return &Error{Code: CodeForbidden, Message: "forbidden"} }
func NotFound() *Error                 { return &Error{Code: CodeNotFound, Message: "not found"} }
func Conflict() *Error                 { return &Error{Code: CodeConflict, Message: "conflict"} }

// ConflictBecause reports a request the current state does not allow, with why.
func ConflictBecause(message string) *Error { return &Error{Code: CodeConflict, Message: message} }

// NotCancellable reports work that cannot be stopped, with why.
func NotCancellable(message string) *Error { return &Error{Code: CodeNotCancellable, Message: message} }

// TooMany reports a request for more items than one request may cover, with the limit.
func TooMany(message string) *Error { return &Error{Code: CodeTooMany, Message: message} }

// NotCompressible reports a file that can no longer be compressed, with why.
func NotCompressible(message string) *Error {
	return &Error{Code: CodeNotCompressible, Message: message}
}

func ROMAlreadyExists(fileID, sha256 string) *Error {
	return &Error{Code: CodeROMAlreadyExists, Message: "rom already exists", ExistingROMFileID: &fileID, SHA256: &sha256}
}

// BIOSAlreadyExists reports that a BIOS file is already on the server, as the entry biosID.
func BIOSAlreadyExists(biosID, sha256 string) *Error {
	appError := &Error{Code: CodeBIOSAlreadyExists, Message: "bios already exists", ExistingBIOSID: &biosID}
	if sha256 != "" {
		appError.SHA256 = &sha256
	}
	return appError
}

// AlreadyInLibrary reports that the requester already has a ROM a share link offers.
func AlreadyInLibrary() *Error {
	return &Error{Code: CodeAlreadyInLibrary, Message: "this rom is already in your library"}
}

func UploadTooLarge(actualBytes, maxBytes int64) *Error {
	return &Error{Code: CodeUploadTooLarge, Message: fmt.Sprintf("upload size exceeds limit: actual_bytes=%d, max_bytes=%d", actualBytes, maxBytes)}
}

func UnsupportedUploadType(reason string) *Error {
	return &Error{Code: CodeUnsupportedUpload, Message: reason}
}

func UnsupportedMediaType(message string) *Error {
	return &Error{Code: CodeUnsupportedMediaType, Message: message}
}

// PlatformRequired asks for the platform an upload is for, when it cannot be told.
func PlatformRequired(message string) *Error {
	return &Error{Code: CodePlatformRequired, Message: message}
}

func Internal(cause error) *Error {
	return &Error{Code: CodeInternal, Message: "internal error", Cause: cause}
}

func UpstreamUnavailable(message string, cause error) *Error {
	return &Error{Code: CodeUpstreamUnavailable, Message: message, Cause: cause}
}

// InsufficientStorage reports that the server's disk cannot hold the content.
func InsufficientStorage() *Error {
	return &Error{Code: CodeInsufficientStorage, Message: "the server does not have enough free disk space"}
}

// StorageOffline reports content kept on a volume that cannot be reached, such as a network
// share that is not mounted. It is not missing: it comes back with the volume.
func StorageOffline(volume string) *Error {
	return &Error{Code: CodeStorageOffline, Message: fmt.Sprintf("the storage %q holding this content is offline", volume)}
}

func RateLimited() *Error {
	return &Error{Code: CodeRateLimited, Message: "too many attempts, try again later"}
}

func IsCode(err error, code Code) bool {
	var appError *Error
	return errors.As(err, &appError) && appError.Code == code
}
