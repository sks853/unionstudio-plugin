# 构建全部插件并打成插件包。
#
#   pwsh scripts/build.ps1              # 构建 + 打包 → dist/
#   pwsh scripts/build.ps1 -NoZip       # 只构建，不打包
#   pwsh scripts/build.ps1 -OutDir D:\tmp\out
#
# 产物：
#   dist/<id>/                        可直接安装的插件目录
#   dist/unionstudio-<id>-<version>.zip  插件包（zip 根目录就是 plugin.json 所在目录）
[CmdletBinding()]
param(
    [string]$OutDir = (Join-Path (Split-Path -Parent $PSScriptRoot) 'dist'),
    [switch]$NoZip
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$root = Split-Path -Parent $PSScriptRoot
$pluginRoot = Join-Path $root 'plugins'
$ldflags = '-s -w'

# 平台源码必须可解析：go.mod 用目录替换指向 unionstudio 内核。
$platform = $null
foreach ($line in Get-Content (Join-Path $root 'go.mod')) {
    if ($line -match '^\s*replace\s+unionstudio\s*=>\s*(\S+)\s*$') { $platform = $Matches[1] }
}
if (-not $platform) { throw 'go.mod 里没有 unionstudio 的 replace 行：插件必须针对平台源码编译' }
$platformPath = [IO.Path]::GetFullPath((Join-Path $root $platform))
if (-not (Test-Path -LiteralPath (Join-Path $platformPath 'go.mod'))) {
    throw "平台源码不在 $platformPath。请先执行：go mod edit -replace unionstudio=<平台源码路径>"
}

if (Test-Path -LiteralPath $OutDir) { Remove-Item -LiteralPath $OutDir -Recurse -Force }
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null

$built = @()
foreach ($dir in Get-ChildItem -LiteralPath $pluginRoot -Directory | Sort-Object Name) {
    $id = $dir.Name
    $manifestPath = Join-Path $dir.FullName 'plugin.json'
    if (-not (Test-Path -LiteralPath $manifestPath)) { throw "$id 缺少 plugin.json" }
    $manifest = Get-Content -LiteralPath $manifestPath -Raw | ConvertFrom-Json
    if ($manifest.id -ne $id) { throw "$id 的清单 id 是 $($manifest.id)，必须与目录名一致" }
    $version = if ($manifest.version) { $manifest.version } else { '0.0.0' }

    $stage = Join-Path $OutDir $id
    New-Item -ItemType Directory -Force -Path $stage | Out-Null

    # 入口：entry 为空表示纯页面插件，不需要编译。
    $entry = if ($manifest.PSObject.Properties.Name -contains 'entry') { $manifest.entry } else { '' }
    if ($entry) {
        if ([IO.Path]::IsPathRooted($entry) -or $entry -split '[\\/]' -contains '..') {
            throw "$id 的 entry 必须是包内相对路径：$entry"
        }
        if (-not $entry.EndsWith('.exe')) { throw "$id 的 entry 必须以 .exe 结尾：$entry" }
        $target = Join-Path $stage $entry
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $target) | Out-Null
        Push-Location $root
        try {
            & go build -trimpath -ldflags $ldflags -o $target ('./plugins/' + $id)
            if ($LASTEXITCODE -ne 0) { throw "编译 $id 失败（exit $LASTEXITCODE）" }
        } finally {
            Pop-Location
        }
    }

    # 包内资源：清单、页面、静态文件，不含 Go 源码与说明文件。
    Copy-Item -LiteralPath $manifestPath -Destination $stage -Force
    Get-ChildItem -LiteralPath $dir.FullName -File |
        Where-Object { $_.Extension -notin '.go', '.md' } |
        ForEach-Object { Copy-Item -LiteralPath $_.FullName -Destination $stage -Force }

    $zip = $null
    if (-not $NoZip) {
        $zip = Join-Path $OutDir ("unionstudio-{0}-{1}.zip" -f $id, $version)
        if (Test-Path -LiteralPath $zip) { Remove-Item -LiteralPath $zip -Force }
        Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zip -CompressionLevel Optimal
    }

    $built += [pscustomobject]@{
        id      = $id
        version = $version
        kind    = if ($manifest.kind) { $manifest.kind } else { 'oneshot' }
        entry   = $entry
        zip     = $zip
    }
}

$built | Format-Table -AutoSize
Write-Output ("完成：{0} 个插件，产物在 {1}" -f $built.Count, $OutDir)