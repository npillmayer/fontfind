// Package systemfont matches saved font catalogs and explicitly manages their
// import, inspection and refresh. Readers accept fontconfig, macOS, Windows/WPF
// and Google exports on any host; running a platform exporter is a separate action.
//
// MatchCatalogs ranks ordered preferences for supported static fonts and reloads
// catalogs on each call. MatchCatalogsForPreparation additionally inspects relevant
// files to select collection faces or TrueType instances, returning an executable
// plan without invoking a helper. Google sources must be supplied explicitly.
//
// FindStrict and FindLocalFontStrict require verified literal family, numeric
// weight and slant matches. Unsupported or unresolved candidates in the requested
// family remain errors, even beside a valid candidate. Strict lookup never scans
// directories. Legacy Find may use host directory enumeration only when saved
// catalogs are absent; those results have unverified metadata.
//
// The default installed catalog locations are relative to IO.UserConfigDir():
// <appkey>/fontconfig/fontlist.txt, <appkey>/macos/fonts.json and
// <appkey>/windows/fonts.json, in that order. Only absence tries the next source.
// Fontconfig and Windows supply catalog attributes; macOS weight and slant are
// read only from relevant family files. Nil IO uses OS access; custom IO controls
// catalog and font reads but not directory enumeration or publication writes.
//
// InspectCatalog reads metadata only. ImportCatalog validates and publishes saved
// bytes. RefreshCatalog explicitly executes an exporter or fetches Google metadata.
// After import or refresh, recreate cached locators and their registries.
package systemfont
