`fonts.json` is a synthetic Version 1 exporter-schema fixture. Its paths are
fictional; it is not evidence that the PowerShell/WPF exporter was run here.
Portable Go tests consume it without installed fonts, PowerShell or network IO.

`exporter_windows_test.go` stages the embedded production scripts through
`fontfind.WriteWindowsExporter` and copies only the test harness from the source
checkout. It writes the existing x/image Go font fixtures to a separate temporary
directory, runs the exporter tests from there and passes the resulting
`exported.json` directly to the Go reader. The PowerShell harness accepts an
explicit output path so Windows runs can retain that generated catalog for
inspection. It never writes registry keys or changes the real saved catalog.
