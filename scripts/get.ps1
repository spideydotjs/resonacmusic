$ErrorActionPreference = 'Stop'

$Owner = 'spideydotjs'
$Repo = 'resonacmusic'
$Release = "https://github.com/$Owner/$Repo/releases/latest/download"
$InstallRoot = Join-Path $env:LOCALAPPDATA 'Programs\Resonac'
$NativeArchitecture = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
if ($NativeArchitecture -eq 'ARM64') {
    $Architecture = 'arm64'
} elseif ($NativeArchitecture -eq 'AMD64') {
    $Architecture = 'amd64'
} else {
    throw "Unsupported Windows architecture: $NativeArchitecture. Resonac releases support amd64 and arm64."
}
$Asset = "resonac-windows-$Architecture.zip"
$TempRoot = Join-Path ([System.IO.Path]::GetTempPath()) ([System.Guid]::NewGuid().ToString())

try {
    if (-not (Get-Command mpv -ErrorAction SilentlyContinue)) {
        throw 'mpv is required. Install mpv from https://mpv.io/installation/ and make sure mpv.exe is on PATH.'
    }
    $Python = Get-Command py -ErrorAction SilentlyContinue
    if (-not $Python) { $Python = Get-Command python -ErrorAction SilentlyContinue }
    if (-not $Python) { throw 'Python 3 is required. Install it from https://www.python.org/downloads/windows/ and add it to PATH.' }

    New-Item -ItemType Directory -Force -Path $TempRoot | Out-Null
    $Archive = Join-Path $TempRoot $Asset
    $Checksums = Join-Path $TempRoot 'SHA256SUMS'
    Invoke-WebRequest -Uri "$Release/$Asset" -OutFile $Archive
    Invoke-WebRequest -Uri "$Release/SHA256SUMS" -OutFile $Checksums

    $Expected = (Get-Content $Checksums | Where-Object { $_ -match "\s+$([regex]::Escape($Asset))$" } | Select-Object -First 1) -replace '\s+.*$', ''
    if (-not $Expected) { throw 'The release checksum does not include the downloaded archive.' }
    $Actual = (Get-FileHash -Algorithm SHA256 -Path $Archive).Hash.ToLowerInvariant()
    if ($Expected.ToLowerInvariant() -ne $Actual) { throw 'Archive checksum verification failed.' }

    Expand-Archive -Path $Archive -DestinationPath $TempRoot -Force
    $Payload = Join-Path $TempRoot "resonac-windows-$Architecture"
    New-Item -ItemType Directory -Force -Path $InstallRoot | Out-Null
    Copy-Item -Path (Join-Path $Payload 'resonac.exe') -Destination $InstallRoot -Force
    Copy-Item -Path (Join-Path $Payload 'helper') -Destination $InstallRoot -Recurse -Force
    Copy-Item -Path (Join-Path $Payload 'LICENSE') -Destination $InstallRoot -Force
    Copy-Item -Path (Join-Path $Payload 'README.md') -Destination $InstallRoot -Force

    $Venv = Join-Path $InstallRoot 'runtime'
    if ($Python.Name -eq 'py.exe' -or $Python.Name -eq 'py') {
        & $Python.Source -3 -m venv $Venv
    } else {
        & $Python.Source -m venv $Venv
    }
    if ($LASTEXITCODE -ne 0) { throw 'Could not create the Python environment.' }
    $VenvPython = Join-Path $Venv 'Scripts\python.exe'
    & $VenvPython -m pip install --disable-pip-version-check --upgrade -r (Join-Path $Payload 'helper\requirements.txt')
    if ($LASTEXITCODE -ne 0) { throw 'Could not install Resonac Python dependencies.' }

    $UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $PathEntries = @($UserPath -split ';' | Where-Object { $_ })
    if ($PathEntries -notcontains $InstallRoot) {
        [Environment]::SetEnvironmentVariable('Path', (($PathEntries + $InstallRoot) -join ';'), 'User')
    }
    $env:Path = "$InstallRoot;$env:Path"
    Write-Host "Resonac installed to $InstallRoot"
    Write-Host 'Open a new terminal and run: resonac'
} finally {
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $TempRoot
}
