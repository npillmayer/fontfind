package googlefont

import (
	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate"
	"github.com/npillmayer/schuko"
	"github.com/npillmayer/schuko/schukonf/testconfig"
	"github.com/npillmayer/schuko/tracing"
)

// tracer writes to trace with key 'tyse.font'
func tracer() tracing.Trace {
	return tracing.Select("fontfind")
}

// USE_SYSTEM_IO is a nil IO value selecting OS-backed defaults. Passing nil
// directly has the same effect; changing this variable does not change defaults.
var USE_SYSTEM_IO IO = nil

// Find creates a legacy FontLocator combining online discovery and download.
// For saved catalogs and explicit download permission, use CatalogEntries and Obtain.
// hostio may be nil (USE_SYSTEM_IO) to use the OS-backed default implementation.
// Each locator initializes its own directory once, retaining initialization
// errors too. Create a new locator to retry or change configuration. Do not mutate
// conf during use; custom IO must support concurrent calls if the locator is shared.
func Find(conf schuko.Configuration, hostio IO) locate.FontLocator {
	svc := newGoogleService(hostio)
	return func(descr fontfind.Descriptor) (fontfind.ScalableFont, error) {
		pattern := descr.Pattern
		style := descr.Style
		weight := descr.Weight
		return svc.findGoogleFont(conf, pattern, style, weight)
	}
}

// SimpleConfig returns a minimal configuration containing only "app-key".
func SimpleConfig(appkey string) schuko.Configuration {
	conf := make(testconfig.Conf)
	conf.Set("app-key", appkey)
	return conf
}
