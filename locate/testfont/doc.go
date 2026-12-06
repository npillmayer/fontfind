// Package testfont supplies a legacy locator over an application's embedded
// testdata directory. It supports self-contained font fixtures without host font
// installation or network requests.
//
// Find checks files directly within testdata, using filename style/weight guesses.
// A miss returns the last file in that directory, so callers testing selection
// must check the returned resource name. Its metadata is unverified and cannot
// satisfy a strict resolver pipeline.
package testfont
