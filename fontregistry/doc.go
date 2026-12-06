/*
Package fontregistry caches resolved fontfind.ScalableFont resources in memory.

New constructs an independent registry. GlobalRegistry supplies the shared
registry used by locate's convenience functions. A registry stores resource
descriptors, not font byte snapshots or downloaded files. Methods are safe for
concurrent use; callers must preserve the bound filesystems' own concurrency
contracts and must not copy a Registry after use.

Use NormalizeFontname for legacy descriptor keys and StrictFontKey for strict
requests. Treat both key formats as opaque. A cache miss returns an error even
when a readable fallback accompanies it. Each registry belongs to one resolution
policy; create a fresh one when changing providers, order or configuration.

# License

Governed by a 3-Clause BSD license. License file may be found in the root
folder of this module.

Copyright © 2017–2021 Norbert Pillmayer <norbert@pillmayer.com>
*/
package fontregistry

import "github.com/npillmayer/schuko/tracing"

// tracer writes to trace with key 'tyse.font'
func tracer() tracing.Trace {
	return tracing.Select("tyse.font")
}
