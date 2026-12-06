// Package googlefont selects Google Fonts from saved metadata and obtains static
// fonts with explicit download permission and managed caching.
//
// FetchCatalog retrieves default static-TTF catalog metadata with a supplied API
// key. ValidateCatalog and InspectCatalog operate on saved bytes. CatalogEntries
// supplies matching.Entry values without network access; remote resources require
// Obtain before their bytes can be read. An API key is needed for fetching catalog
// metadata, not for obtaining a selected font or reusing its cached bytes.
//
// Obtain requires an initialized fontfind.Cache. A cache miss requires
// DownloadOptions.AllowDownload; a hit verifies the saved bytes without HTTP.
// Corruption and unsupported candidates remain errors. No operation silently
// refreshes saved metadata, evicts objects or selects a remote variable font.
//
// Find, FindGoogleFont and ListGoogleFonts retain the legacy combined online
// lookup behavior and separate cache layout. Their IO and SimpleConfig apply to
// that workflow; they do not configure saved-catalog matching or managed caching.
package googlefont
