package fontfind

// CatalogRecord is a metadata-only view of one saved reader record. It is not a
// selected or inspected font. Resource is the catalog's original file path or
// remote URL, not a confirmed local path. Attributes retains unknown values
// (zero weight and empty slant); no metadata is inferred from filenames/styles.
// Windows family aliases may appear as separate records for the same resource.
type CatalogRecord struct {
	Resource   string
	Attributes Attributes
	Scope      RegistrationScope
	// TypefaceName is the saved macOS typeface identity, when provided. It has
	// not been checked against the file's PostScript name.
	TypefaceName string
	// Problem explains why this record alone cannot establish an ordinary
	// static match, retaining errors.Is/As causes. Nil means the catalog has
	// sufficient metadata, not that bytes exist, are valid, or match uniquely.
	// Targeted inspection/preparation can resolve some non-nil problems.
	Problem error `json:"-"`
}
