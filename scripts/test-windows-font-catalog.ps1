# Controlled Windows-only tests. No Pester, installed font, registry mutation,
# network or compiled helper dependency. Invoked by exporter_windows_test.go.
[CmdletBinding()]
param([Parameter(Mandatory)][string] $FixtureDir,
      [Parameter(Mandatory)][string] $OutputPath)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
Import-Module (Join-Path $PSScriptRoot 'WindowsFontCatalog.psm1') -Force

function Assert-True($Condition, [string] $Message) {
    if (-not $Condition) { throw $Message }
}
function Assert-Throws([scriptblock] $Action, [string] $Pattern) {
    try { & $Action | Out-Null }
    catch {
        if ($_.Exception.Message -notmatch $Pattern) { throw "Unexpected failure: $($_.Exception.Message)" }
        return
    }
    throw "Expected failure matching $Pattern"
}
function New-Entry([string] $Name, [string] $File, [string] $Scope = 'System') {
    [PSCustomObject]@{ Name = $Name; File = $File; Scope = $Scope }
}

$regular = Join-Path $FixtureDir 'Regular.ttf'
$inventory = @(
    (New-Entry 'Misleading Bold (TrueType)' $regular),
    (New-Entry 'Go Bold' (Join-Path $FixtureDir 'Bold.ttf') 'User'),
    (New-Entry 'Go Italic' (Join-Path $FixtureDir 'Italic.ttf')),
    (New-Entry 'Go Bold Italic' (Join-Path $FixtureDir 'BoldItalic.ttf'))
)
$catalog = Export-WindowsFontCatalog -OutputPath $OutputPath -ReadInventory ({ $inventory }.GetNewClosure())
Assert-True ($catalog.Complete -and $catalog.Fonts.Count -eq 4) 'Wrong exported cardinality'
$byFile = @{}
foreach ($record in $catalog.Fonts) {
    $byFile[[IO.Path]::GetFileName($record.File)] = $record
    Assert-True ($record.FamilyNames.Name -contains 'Go') 'WPF did not report Go family'
    Assert-True ($record.Status -eq 'supported' -and -not $record.Variable -and $record.FaceCount -eq 1) 'Standalone fixture rejected'
}
Assert-True ($byFile['Regular.ttf'].Weight -eq 400 -and $byFile['Regular.ttf'].Slant -eq 'upright') 'Registry label overrode WPF'
Assert-True ($byFile['Bold.ttf'].Weight -eq 700 -and $byFile['Bold.ttf'].Scope -eq 'User') 'Weight/scope lost'
Assert-True ($byFile['Italic.ttf'].Weight -eq 400 -and $byFile['Italic.ttf'].Slant -eq 'italic') 'Italic metadata lost'
Assert-True ($byFile['BoldItalic.ttf'].Weight -eq 700 -and $byFile['BoldItalic.ttf'].Slant -eq 'italic') 'Bold italic metadata lost'

# Atomic replacement succeeds; failed refreshes leave the same destination intact.
$before = [IO.File]::ReadAllText($OutputPath)
Export-WindowsFontCatalog -OutputPath $OutputPath -ReadInventory ({ $inventory }.GetNewClosure()) | Out-Null
Assert-True ([IO.File]::ReadAllText($OutputPath) -ceq $before) 'Export not deterministic'
Assert-Throws { Export-WindowsFontCatalog -OutputPath $OutputPath -ReadInventory { throw 'registry denied' } } 'registry denied'
Assert-Throws { Export-WindowsFontCatalog -OutputPath $OutputPath -ReadInventory ({ $inventory }.GetNewClosure()) -InitializeWpf { throw 'WPF unavailable' } } 'WPF unavailable'
Assert-Throws { Export-WindowsFontCatalog -OutputPath $OutputPath -ReadInventory ({ $inventory }.GetNewClosure()) -ReadMetadata { throw 'unreadable font' } } 'Incomplete font export'
Assert-True ([IO.File]::ReadAllText($OutputPath) -ceq $before) 'Failed refresh changed destination'
$bytes = [IO.File]::ReadAllBytes($OutputPath)
Assert-True (-not ($bytes.Length -ge 3 -and $bytes[0] -eq 239 -and $bytes[1] -eq 187 -and $bytes[2] -eq 191)) 'Exporter wrote UTF-8 BOM'

foreach ($records in @(@(), @($inventory[0]))) {
    $small = New-WindowsFontCatalog -Inventory $records
    $json = ConvertTo-Json -InputObject $small -Depth 8
    Assert-True ($json -match '"Fonts"\s*:\s*\[') 'Zero/single record became a scalar'
    Assert-True (@(($json | ConvertFrom-Json).Fonts).Count -eq $records.Count) 'Wrong JSON cardinality'
}
$duplicate = New-WindowsFontCatalog -Inventory @($inventory[0], (New-Entry 'Other registration' $regular 'User'))
Assert-True ($duplicate.Fonts.Count -eq 2) 'Exporter hid duplicate registrations'
$reordered = @($inventory); [Array]::Reverse($reordered)
$second = New-WindowsFontCatalog -Inventory $reordered
Assert-True ((ConvertTo-Json -InputObject $second -Depth 8) -ceq (ConvertTo-Json -InputObject $catalog -Depth 8)) 'Registry order changed output'

# Inventory and path resolution use supplied sources, never the real registry.
$found = @(Get-WindowsFontInventory -ReadKey {
    param($Path)
    if ($Path.StartsWith('HKCU:')) { throw [System.Management.Automation.ItemNotFoundException]::new('missing key') }
    [PSCustomObject]@{ Name = 'Mock'; File = 'Regular.ttf' }
})
Assert-True ($found.Count -eq 1 -and $found[0].Scope -eq 'System') 'Missing optional key handling failed'
Assert-Throws { Get-WindowsFontInventory -ReadKey { throw [UnauthorizedAccessException]::new('denied') } } 'denied'
$userRoot = Join-Path $FixtureDir 'User Fonts'
$systemEntry = New-Entry 'Relative' 'Regular.ttf'
$userEntry = New-Entry 'Relative' 'Regular.ttf' 'User'
Assert-True ((Resolve-WindowsFontPath $systemEntry $FixtureDir $userRoot) -eq $regular) 'System basename root changed'
Assert-True ((Resolve-WindowsFontPath $userEntry $FixtureDir $userRoot) -eq (Join-Path $userRoot 'Regular.ttf')) 'User basename root changed'
Assert-True ((Resolve-WindowsFontPath $inventory[0] $userRoot $userRoot) -eq $regular) 'Absolute path changed'
foreach ($badPath in @('C:relative.ttf', '\root-relative.ttf', '..\outside.ttf')) {
    Assert-Throws { Resolve-WindowsFontPath (New-Entry 'Bad path' $badPath) $FixtureDir $userRoot } 'Unresolved'
}
Assert-True ((Resolve-WindowsFontPath (New-Entry 'UNC' '\\server\share\Font.ttf')) -eq '\\server\share\Font.ttf') 'UNC path changed'

# Unicode is built from code points so this test itself is readable in PS 5.1
# without relying on the script source's encoding.
$unicodeName = 'Pr' + [char]0x00fc + 'fschrift'
$unicodeFile = Join-Path $FixtureDir ($unicodeName + '.ttf')
[IO.File]::Copy($regular, $unicodeFile, $true)
$unicode = New-WindowsFontCatalog -Inventory @((New-Entry $unicodeName $unicodeFile))
$roundTrip = (ConvertTo-Json -InputObject $unicode -Depth 8) | ConvertFrom-Json
Assert-True ($roundTrip.Fonts[0].Name -ceq $unicodeName -and $roundTrip.Fonts[0].File -ceq $unicodeFile) 'Unicode JSON changed'

# A genuine TTC assembled from controlled Go fonts, including all face names.
$ttc = New-WindowsFontCatalog -Inventory @((New-Entry 'Collection' (Join-Path $FixtureDir 'Collection.ttc')))
Assert-True ($ttc.Fonts.Count -eq 2) 'Collection faces disappeared'
foreach ($record in $ttc.Fonts) { Assert-True ($record.Status -eq 'unsupported' -and $record.FaceCount -eq 2) 'Collection marked supported' }
[IO.File]::Copy((Join-Path $FixtureDir 'Collection.ttc'), (Join-Path $FixtureDir 'Hidden.ttf'), $true)
$hidden = New-WindowsFontCatalog -Inventory @((New-Entry 'Hidden collection' (Join-Path $FixtureDir 'Hidden.ttf')))
Assert-True ($hidden.Fonts[0].Format -eq 'collection' -and $hidden.Fonts[0].Status -eq 'unsupported') 'Collection detected by extension only'

# Header-level variable detection is independent of whether WPF can load axes.
$variable = @(Get-FontContainerFaces ([IO.File]::ReadAllBytes((Join-Path $FixtureDir 'VariableHeader.ttf'))))
Assert-True ($variable.Count -eq 1 -and $variable[0].Variable) 'fvar was not detected'
Assert-Throws { Get-FontContainerFaces ([byte[]]@(0, 1)) } 'Truncated'
Write-Output 'Windows exporter controlled tests passed.'
