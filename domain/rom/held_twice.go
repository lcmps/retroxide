package rom

// HeldTwice is a disc the library stores in two files: an ISO and its CHD, or two files that
// were indexed before discs had identities.
type HeldTwice struct {
	Files [2]ROMFile
	// Titles are those of the ROMs using each file.
	Titles [2][]string
	// Shared reports a ROM or BIOS entry using both files, or one that is a BIOS: they are not
	// merged.
	Shared bool
}
