# 去掉桌面/开始菜单快捷方式左下角那个小箭头（当前用户有效，可还原）
#
#   pwsh -File tools\no_shortcut_arrow.ps1            # 去掉箭头
#   pwsh -File tools\no_shortcut_arrow.ps1 -Restore   # 还原
#
# 原理：Shell Icons 的 29 号图标就是快捷方式叠加的那枚小箭头，把它指向一张全透明的 ico，
# 箭头就没了。这是当前用户级的设置，桌面、开始菜单、任务栏的快捷方式一起变。
#
# 两个坑（都踩过）：
#   1) 透明 ico 必须带 16/24/32/48 这些小尺寸。只给一张 256 的，Shell 取叠加图标时
#      加载失败会直接退回默认箭头，看着像「设置没生效」。这里手工写 ICO 结构，塞多尺寸 PNG。
#   2) 改完必须清图标缓存再重启 explorer，光 ie4uinit -show 不够。
param([switch]$Restore)

$ErrorActionPreference = "Stop"
$key = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\Shell Icons"
$dir = Join-Path $env:LOCALAPPDATA "YunRemote"
$blank = Join-Path $dir "blank.ico"
$bak = Join-Path $dir "shellicons-29.txt"

function Restart-Explorer {
    taskkill /F /IM explorer.exe 2>$null | Out-Null
    Start-Sleep -Milliseconds 1500
    Get-ChildItem (Join-Path $env:LOCALAPPDATA "Microsoft\Windows\Explorer") -Filter "iconcache*.db" -ErrorAction SilentlyContinue |
        Remove-Item -Force -ErrorAction SilentlyContinue
    Start-Process explorer.exe
    Start-Sleep -Milliseconds 2500
    ie4uinit.exe -show 2>$null | Out-Null
}

function New-BlankIco([string]$path) {
    Add-Type -AssemblyName System.Drawing
    $sizes = 16, 24, 32, 48, 64, 128, 256
    $pngs = @()
    foreach ($s in $sizes) {
        $bmp = New-Object System.Drawing.Bitmap $s, $s
        $g = [System.Drawing.Graphics]::FromImage($bmp)
        $g.Clear([System.Drawing.Color]::Transparent)
        $ms = New-Object System.IO.MemoryStream
        $bmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
        $pngs += , $ms.ToArray()
        $g.Dispose(); $bmp.Dispose(); $ms.Dispose()
    }
    $fs = [System.IO.File]::Create($path)
    $bw = New-Object System.IO.BinaryWriter $fs
    $bw.Write([UInt16]0); $bw.Write([UInt16]1); $bw.Write([UInt16]$sizes.Count)
    $offset = 6 + 16 * $sizes.Count
    for ($i = 0; $i -lt $sizes.Count; $i++) {
        $s = $sizes[$i]
        $b = if ($s -ge 256) { 0 } else { $s }
        $bw.Write([byte]$b); $bw.Write([byte]$b)
        $bw.Write([byte]0); $bw.Write([byte]0)
        $bw.Write([UInt16]1); $bw.Write([UInt16]32)
        $bw.Write([UInt32]$pngs[$i].Length); $bw.Write([UInt32]$offset)
        $offset += $pngs[$i].Length
    }
    foreach ($p in $pngs) { $bw.Write($p) }
    $bw.Flush(); $bw.Dispose(); $fs.Dispose()
}

if (-not (Test-Path $dir)) { New-Item -ItemType Directory -Path $dir | Out-Null }

if ($Restore) {
    if (Test-Path $bak) {
        $old = (Get-Content $bak -Raw).Trim()
        if ($old) { New-ItemProperty -Path $key -Name "29" -Value $old -PropertyType String -Force | Out-Null }
        else { Remove-ItemProperty -Path $key -Name "29" -ErrorAction SilentlyContinue }
        Remove-Item $bak -Force
        Write-Host "已还原快捷方式箭头"
    } else {
        Write-Host "没有备份，未做修改"
    }
    Restart-Explorer
    return
}

# 备份原值（空字符串表示原本就没有这个键）
if (-not (Test-Path $bak)) {
    $cur = ""
    if (Test-Path $key) {
        $p = Get-ItemProperty -Path $key -Name "29" -ErrorAction SilentlyContinue
        if ($p) { $cur = [string]$p."29" }
    }
    Set-Content -Path $bak -Value $cur -NoNewline -Encoding utf8
    Write-Host "原值已备份到 $bak"
}

New-BlankIco $blank
Write-Host "透明图标已生成：$blank ($((Get-Item $blank).Length) 字节)"

if (-not (Test-Path $key)) { New-Item -Path $key -Force | Out-Null }
New-ItemProperty -Path $key -Name "29" -Value $blank -PropertyType String -Force | Out-Null
Write-Host "Shell Icons\29 -> $blank"
Restart-Explorer
Write-Host "完成。任务栏会闪一下是正常的。"
