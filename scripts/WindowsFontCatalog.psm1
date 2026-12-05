# Windows PowerShell 5.1+. Loads installed WPF; no compiled source or P/Invoke.
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Get-WindowsFontInventory {
    [CmdletBinding()]
    param([scriptblock] $ReadKey = {
        param($Path)
        $key = Get-Item -LiteralPath $Path -ErrorAction Stop
        try {
            foreach ($name in $key.GetValueNames()) {
                [PSCustomObject]@{
                    Name = $name
                    File = $key.GetValue($name, $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
                }
            }
        } finally { $key.Close() }
    })
    foreach ($scope in @('System', 'User')) {
        $hive = if ($scope -eq 'System') { 'HKLM' } else { 'HKCU' }
        $path = "${hive}:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts"
        try { $entries = @(& $ReadKey $path) }
        catch [System.Management.Automation.ItemNotFoundException] { continue }
        foreach ($entry in $entries) {
            if ($entry.File -isnot [string] -or [string]::IsNullOrWhiteSpace($entry.File)) {
                throw "Invalid font registry value at $path : $($entry.Name)"
            }
            [PSCustomObject]@{ Name = $entry.Name; File = $entry.File; Scope = $scope }
        }
    }
}

function Resolve-WindowsFontPath {
    [CmdletBinding()]
    param([Parameter(Mandatory)] $Entry,
          [string] $SystemFonts = [Environment]::GetFolderPath('Fonts'),
          [string] $UserFonts = (Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Microsoft\Windows\Fonts'))
    if ($Entry.Scope -notin @('System', 'User')) { throw "Invalid font scope: $($Entry.Scope)" }
    $file = [Environment]::ExpandEnvironmentVariables($Entry.File)
    if ($file -match '^[A-Za-z]:[\\/]' -or $file -match '^\\\\[^\\/?\.][^\\/]*[\\/][^\\/]+[\\/]') {
        return [IO.Path]::GetFullPath($file)
    }
    # Registry basenames use their scope's font directory, never the current directory.
    if ([string]::IsNullOrWhiteSpace($file) -or $file -match '[\\/:*?"\x00]' -or $file -in @('.', '..')) {
        throw "Unresolved font registry path: $file"
    }
    $root = if ($Entry.Scope -eq 'System') { $SystemFonts } else { $UserFonts }
    if ([string]::IsNullOrWhiteSpace($root)) { throw "Font directory unavailable for $($Entry.Scope)" }
    return [IO.Path]::GetFullPath((Join-Path $root $file))
}

function Read-FontUInt16([byte[]] $Data, [long] $Offset) {
    if ($Offset -lt 0 -or $Offset + 2 -gt $Data.LongLength) { throw 'Truncated font header/table directory' }
    return [int]$Data[$Offset] * 256 + [int]$Data[$Offset + 1]
}

function Read-FontUInt32([byte[]] $Data, [long] $Offset) {
    if ($Offset -lt 0 -or $Offset + 4 -gt $Data.LongLength) { throw 'Truncated font header/table directory' }
    return [long]$Data[$Offset] * 16777216 + [long]$Data[$Offset + 1] * 65536 + [long]$Data[$Offset + 2] * 256 + [long]$Data[$Offset + 3]
}

function Get-FontContainerFaces {
    param([byte[]] $Data)
    $signature = Read-FontUInt32 $Data 0
    $collection = $signature -eq 0x74746366 # ttcf, including a collection mislabeled .ttf
    $offsets = @(0)
    if ($collection) {
        $version = Read-FontUInt32 $Data 4
        $count = Read-FontUInt32 $Data 8
        if ($version -notin @(0x10000, 0x20000) -or $count -lt 1 -or $count -gt 4096 -or 12 + 4 * $count -gt $Data.LongLength) {
            throw 'Invalid or unsupported collection header'
        }
        $offsets = @(for ($i = 0; $i -lt $count; $i++) { Read-FontUInt32 $Data (12 + 4 * $i) })
    }
    for ($index = 0; $index -lt $offsets.Count; $index++) {
        $offset = $offsets[$index]
        $sfnt = (Read-FontUInt32 $Data $offset) -in @(0x10000, 0x4f54544f, 0x74727565)
        $variable = $false
        if ($sfnt) {
            $count = Read-FontUInt16 $Data ($offset + 4)
            if ($count -gt 4096 -or $offset + 12 + 16 * $count -gt $Data.LongLength) { throw 'Invalid SFNT directory' }
            for ($table = 0; $table -lt $count; $table++) {
                $record = $offset + 12 + 16 * $table
                $tag = Read-FontUInt32 $Data $record
                $start = Read-FontUInt32 $Data ($record + 8)
                $length = Read-FontUInt32 $Data ($record + 12)
                if ($start + $length -gt $Data.LongLength) { throw 'SFNT table outside file' }
                if ($tag -eq 0x66766172) { $variable = $true } # fvar
            }
        }
        $format = if ($collection) { 'collection' } elseif ($sfnt) { 'sfnt' } else { 'unsupported' }
        [PSCustomObject]@{ FaceIndex = $index; FaceCount = $offsets.Count; Variable = $variable; Format = $format }
    }
}

function Initialize-FontWpf {
    try { Add-Type -AssemblyName PresentationCore -ErrorAction Stop }
    catch { throw "Installed WPF PresentationCore is required for font export: $($_.Exception.Message)" }
}

function Get-WpfFontRecords {
    param([string] $File)
    # Header checks establish collection/variable support, independently of WPF
    # style metadata. Every collection face is named, but remains unsupported.
    $faces = @(Get-FontContainerFaces ([IO.File]::ReadAllBytes($File)))
    foreach ($face in $faces) {
        $uri = [UriBuilder]::new([Uri]::new($File))
        $uri.Fragment = $face.FaceIndex.ToString([Globalization.CultureInfo]::InvariantCulture)
        $glyph = [System.Windows.Media.GlyphTypeface]::new($uri.Uri)
        $names = @($glyph.FamilyNames.GetEnumerator() | ForEach-Object {
            [PSCustomObject]@{ Language = $_.Key.Name; Name = $_.Value }
        } | Sort-Object Language, Name -Culture en-US -CaseSensitive)
        if ($names.Count -eq 0) { throw "No trustworthy family names: $File" }
        $slant = if ($glyph.Style -eq [System.Windows.FontStyles]::Normal) { 'upright' }
                 elseif ($glyph.Style -eq [System.Windows.FontStyles]::Italic) { 'italic' }
                 elseif ($glyph.Style -eq [System.Windows.FontStyles]::Oblique) { 'oblique' }
                 else { '' }
        $unsupported = $face.Format -ne 'sfnt' -or $face.FaceCount -ne 1 -or $face.FaceIndex -ne 0 -or
                       $face.Variable -or [IO.Path]::GetExtension($File) -in @('.ttc', '.otc') -or
                       $glyph.StyleSimulations -ne [System.Windows.Media.StyleSimulations]::None
        $status = if ($unsupported) { 'unsupported' } elseif ($slant -eq '') { 'unverified' } else { 'supported' }
        $reason = if ($unsupported) { 'Collection, variable, non-standalone or simulated face' }
                  elseif ($slant -eq '') { 'Unknown WPF slant' } else { '' }
        [PSCustomObject]@{
            FamilyNames = $names
            Weight = $glyph.Weight.ToOpenTypeWeight()
            Slant = $slant
            Format = $face.Format
            FaceIndex = $face.FaceIndex
            FaceCount = $face.FaceCount
            Variable = $face.Variable
            Status = $status
            Reason = $reason
        }
    }
}

function New-WindowsFontCatalog {
    [CmdletBinding()]
    param([Parameter(Mandatory)][AllowEmptyCollection()][object[]] $Inventory,
          [scriptblock] $InitializeWpf = { Initialize-FontWpf },
          [scriptblock] $ReadMetadata = { param($File) Get-WpfFontRecords $File },
          [string] $SystemFonts = [Environment]::GetFolderPath('Fonts'),
          [string] $UserFonts = (Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Microsoft\Windows\Fonts'))
    & $InitializeWpf | Out-Null
    $records = @(foreach ($entry in ($Inventory | Sort-Object File, Scope, Name -Culture en-US -CaseSensitive)) {
        try {
            $file = Resolve-WindowsFontPath $entry $SystemFonts $UserFonts
            $metadata = @(& $ReadMetadata $file)
            if ($metadata.Count -eq 0) { throw 'No font faces returned' }
            foreach ($face in $metadata) {
                if (@($face.FamilyNames).Count -eq 0) { throw 'No trustworthy family association' }
                foreach ($family in $face.FamilyNames) {
                    if ([string]::IsNullOrWhiteSpace($family.Name)) { throw 'Empty family association' }
                }
                [PSCustomObject]@{
                    Name = $entry.Name; RegistryValue = $entry.File; File = $file; Scope = $entry.Scope
                    FamilyNames = @($face.FamilyNames); Weight = $face.Weight; Slant = $face.Slant
                    Status = $face.Status; Reason = $face.Reason; Format = $face.Format
                    FaceIndex = $face.FaceIndex; FaceCount = $face.FaceCount; Variable = $face.Variable
                }
            }
        } catch {
            # Unknown family coverage makes this whole refresh incomplete. In
            # particular, do not omit an unreadable registration and assert a
            # unique match among the remaining files.
            throw "Incomplete font export at $($entry.Scope)/$($entry.Name) [$($entry.File)]: $($_.Exception.Message)"
        }
    })
    return [PSCustomObject]@{ Version = 1; Complete = $true; Fonts = $records }
}

function Export-WindowsFontCatalog {
    [CmdletBinding()]
    param([Parameter(Mandatory)][string] $OutputPath,
          [scriptblock] $ReadInventory = { Get-WindowsFontInventory },
          [scriptblock] $InitializeWpf = { Initialize-FontWpf },
          [scriptblock] $ReadMetadata = { param($File) Get-WpfFontRecords $File })
    $catalog = New-WindowsFontCatalog -Inventory @(& $ReadInventory) -InitializeWpf $InitializeWpf -ReadMetadata $ReadMetadata
    $json = ConvertTo-Json -InputObject $catalog -Depth 8
    $output = [IO.Path]::GetFullPath($OutputPath)
    $directory = [IO.Path]::GetDirectoryName($output)
    [IO.Directory]::CreateDirectory($directory) | Out-Null
    $temporary = Join-Path $directory ([IO.Path]::GetRandomFileName())
    try {
        [IO.File]::WriteAllText($temporary, $json + [Environment]::NewLine, [Text.UTF8Encoding]::new($false))
        if ([IO.File]::Exists($output)) { [IO.File]::Replace($temporary, $output, $null) }
        else { [IO.File]::Move($temporary, $output) }
    } finally {
        if ([IO.File]::Exists($temporary)) { [IO.File]::Delete($temporary) }
    }
    return $catalog
}

Export-ModuleMember -Function Get-WindowsFontInventory, Resolve-WindowsFontPath, Get-FontContainerFaces, Initialize-FontWpf, Get-WpfFontRecords, New-WindowsFontCatalog, Export-WindowsFontCatalog
