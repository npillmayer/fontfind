# Explicit export/refresh only. fontfind never invokes this script during lookup.
# Requires Windows PowerShell 5.1+ and the installed WPF runtime.
[CmdletBinding()]
param([string] $AppKey = 'fontfind', [string] $OutputPath)
$ErrorActionPreference = 'Stop'
Import-Module (Join-Path $PSScriptRoot 'WindowsFontCatalog.psm1') -Force
if ([string]::IsNullOrWhiteSpace($OutputPath)) {
    if ([string]::IsNullOrWhiteSpace($AppKey) -or $AppKey -match '[\\/:]' -or $AppKey -in @('.', '..')) {
        throw 'AppKey must be a single nonempty directory name'
    }
    $OutputPath = Join-Path ([Environment]::GetFolderPath('ApplicationData')) "$AppKey\windows\fonts.json"
}
Export-WindowsFontCatalog -OutputPath $OutputPath | Out-Null
Write-Output "Saved Windows font catalog: $([IO.Path]::GetFullPath($OutputPath))"
